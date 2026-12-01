"""CLI entry point for the evaluation layer."""

from __future__ import annotations

import argparse
import json
import os
import sys
from pathlib import Path

from . import baseline as baseline_mod
from .config import PROFILES, Settings, judge_env, resolve_settings_env
from .dataset import Dataset, load as load_dataset
from .metrics import HitRateAtK, MRRAtK, NDCGAtK, RecallAtK
from .runner import RunResult, execute


def repo_root() -> Path:
    return Path(__file__).resolve().parents[2]


def aggregate(results, dataset: Dataset, top_k: int) -> dict:
    buckets: dict[str, list] = {"all": results}
    for lang in ("zh", "en", "mixed"):
        buckets[lang] = [r for r in results if r.lang == lang]
    out: dict[str, dict] = {}
    for name, rows in buckets.items():
        if not rows:
            continue
        qrels = {q.id: dataset.qrels.get(q.id, {}) for q in dataset.queries}
        ranked = {r.id: r.ranked for r in rows}
        graded = {qid: rels for qid, rels in qrels.items() if qid in ranked}
        recalls = []
        hits = []
        mrrs = []
        ndcgs = []
        for r in rows:
            rel = set(qrels.get(r.id, {}))
            top = r.ranked[:top_k]
            recalls.append(sum(d in rel for d in top) / len(rel) if rel else 0.0)
            hits.append(float(any(d in rel for d in top)))
            mrrs.append(next((1.0 / i for i, d in enumerate(top, 1) if d in rel), 0.0))
            dcg = sum((2 ** graded.get(r.id, {}).get(d, 0) - 1) / __import__("math").log2(i + 1)
                      for i, d in enumerate(top, 1) if graded.get(r.id, {}).get(d, 0) > 0)
            ideal = sorted((g for g in graded.get(r.id, {}).values() if g > 0), reverse=True)[:top_k]
            idcg = sum((2**g - 1) / __import__("math").log2(i + 1) for i, g in enumerate(ideal, 1))
            ndcgs.append(dcg / idcg if idcg else 0.0)
        n = len(rows)
        latencies = sorted(r.latency_ms for r in rows)
        idx = min(int(n * 0.95), n - 1)
        out[name] = {
            "queries": n,
            f"recall_at_{top_k}": sum(recalls) / n,
            "hit_rate": sum(hits) / n,
            "mrr": sum(mrrs) / n,
            f"ndcg_at_{top_k}": sum(ndcgs) / n,
            "latency_p50_ms": latencies[min(int(n * 0.5), n - 1)],
            "latency_p95_ms": latencies[idx],
        }
    return out


def build_report(run: RunResult, dataset: Dataset, settings: Settings) -> dict:
    metrics = aggregate(run.results, dataset, settings.top_k)
    return {
        "dataset": dataset.name,
        "kbcli": settings.kbcli,
        "kbcli_version": run.kbcli_version,
        "profile": settings.env.get("KBCLI_PROFILE", settings.profile),
        "embedder": settings.env.get("KBCLI_EMBEDDER", settings.embedder),
        "top_k": settings.top_k,
        "answers": settings.answers,
        "semantic": settings.semantic,
        "metrics": metrics,
        "per_query": [
            {
                "id": r.id,
                "lang": r.lang,
                "type": r.type,
                "query": r.query,
                "ranked": r.ranked[: settings.top_k],
                "latency_ms": round(r.latency_ms, 2),
                "answer": r.answer,
                "intent": r.intent,
                "degraded": r.degraded,
                "translation_applied": r.translation_applied,
            }
            for r in run.results
        ],
    }


def run_profile(args: argparse.Namespace, profile: str | None, out: Path | None) -> dict:
    root = repo_root()
    env, selected, chosen_embedder = resolve_settings_env(
        root,
        profile if profile is not None else getattr(args, "profile", None),
        getattr(args, "embedder", None),
        getattr(args, "translation", None),
        getattr(args, "intent", None),
    )
    settings = Settings(
        kbcli=args.kbcli,
        batch_bin=getattr(args, "batch_bin", None) or str(
            Path(args.kbcli).parent / "kbcli-batch"
        ),
        dataset=Path(args.dataset).resolve(),
        out=out or (Path(args.out).resolve() if getattr(args, "out", None)
                    else root / "results" / f"{selected}.json"),
        top_k=args.top_k,
        profile=selected,
        embedder=chosen_embedder,
        answers=args.answers,
        translation=getattr(args, "translation", None) or "off",
        intent=getattr(args, "intent", None) or "off",
        workdir=(Path(args.workdir).resolve() if getattr(args, "workdir", None) else None),
        reuse_index=getattr(args, "reuse_index", None),
        force_reindex=args.force_reindex,
        source_is_docid=args.source_is_docid,
        baseline=Path(args.baseline).resolve() if args.baseline else None,
        tolerance=args.tolerance,
        semantic=args.semantic,
        lang=getattr(args, "lang", "all"),
        env=env,
    )
    dataset = load_dataset(settings.dataset)
    if settings.lang != "all":
        dataset = Dataset(
            dataset.name, dataset.corpus,
            [q for q in dataset.queries if q.lang == settings.lang],
            dataset.qrels, dataset.root,
        )
    run = execute(dataset, settings)
    report = build_report(run, dataset, settings)
    settings.out.parent.mkdir(parents=True, exist_ok=True)
    settings.out.write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf-8")

    if settings.semantic:
        os.environ.update(judge_env(settings))
        from deepeval import evaluate
        from deepeval.test_case import LLMTestCase

        ranked = {r.id: r.ranked for r in run.results}
        test_cases = []
        for q in dataset.queries:
            r = next((x for x in run.results if x.id == q.id), None)
            if r is None:
                continue
            relevant_docs = [doc for doc, grade in dataset.qrels.get(q.id, {}).items() if grade > 0]
            test_cases.append(
                LLMTestCase(
                    name=q.id,
                    input=q.text,
                    actual_output=r.answer,
                    expected_output=q.reference or None,
                    context=relevant_docs,
                    retrieval_context=r.retrieval_context,
                    completion_time=r.latency_ms / 1000.0,
                    tags=[q.lang, q.type],
                )
            )
        metrics = [
            RecallAtK(threshold=0.0, k=settings.top_k, ranked=ranked),
            HitRateAtK(threshold=0.0, k=settings.top_k, ranked=ranked),
            MRRAtK(threshold=0.0, k=settings.top_k, ranked=ranked),
            NDCGAtK(threshold=0.0, k=settings.top_k, ranked=ranked,
                    grades=dataset.qrels),
        ]
        evaluate(test_cases=test_cases, metrics=metrics)

    gate = None
    if settings.baseline:
        gate = baseline_mod.compare(
            report, baseline_mod.load_json(settings.baseline), settings.tolerance
        )
    return {"report": report, "gate": gate, "settings": settings}


def print_summary(result: dict) -> None:
    settings = result["settings"]
    report = result["report"]
    print(f"profile={settings.profile} embedder={settings.embedder}")
    for name, values in report["metrics"].items():
        print(
            f"{name:5s} n={values['queries']:4d} "
            f"recall@{settings.top_k}={values[f'recall_at_{settings.top_k}']:.3f} "
            f"mrr={values['mrr']:.3f} "
            f"p95={values['latency_p95_ms']:.0f}ms"
        )
    print(f"report: {settings.out}")
    gate = result["gate"]
    if gate is not None:
        for row in gate.rows:
            mark = "PASS" if row["pass"] else "FAIL"
            print(f"{mark} {row['metric']}: {row['value']} >= {row['floor']}")


def cmd_run(args: argparse.Namespace) -> int:
    result = run_profile(args, getattr(args, "profile", None), None)
    print_summary(result)
    gate = result["gate"]
    return 0 if gate is None or gate.ok else 1


def cmd_matrix(args: argparse.Namespace) -> int:
    out_dir = Path(args.out_dir).resolve() if args.out_dir else repo_root() / "results"
    out_dir.mkdir(parents=True, exist_ok=True)
    failed = False
    for selected in PROFILES:
        print(f"=== {selected} ===")
        try:
            result = run_profile(args, selected, out_dir / f"{selected}.json")
        except (OSError, ValueError, RuntimeError, json.JSONDecodeError) as exc:
            print(f"error: {selected}: {exc}", file=sys.stderr)
            failed = True
            continue
        print_summary(result)
        if result["gate"] is not None and not result["gate"].ok:
            failed = True
    return 1 if failed else 0


def cmd_baseline(args: argparse.Namespace) -> int:
    report = baseline_mod.load_json(Path(args.report).resolve())
    path = Path(args.out).resolve()
    baseline_mod.write_baseline(report, path)
    print(f"baseline: {path}")
    return 0


def cmd_fetch(args: argparse.Namespace) -> int:
    from .fetch import main as fetch_main

    argv = [
        "--lang", args.lang,
        "--out", args.out,
        "--cache", args.cache,
        "--limit-queries", str(args.limit_queries),
        "--max-shards", str(args.max_shards),
    ]
    return fetch_main(argv)


def cmd_gate(args: argparse.Namespace) -> int:
    report = baseline_mod.load_json(Path(args.report).resolve())
    baseline = baseline_mod.load_json(Path(args.baseline).resolve())
    gate = baseline_mod.compare(report, baseline, args.tolerance)
    for row in gate.rows:
        mark = "PASS" if row["pass"] else "FAIL"
        print(f"{mark} {row['metric']}: {row['value']} >= {row['floor']}")
    return 0 if gate.ok else 1


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(prog="eval", description="kbcli evaluation layer")
    sub = parser.add_subparsers(dest="command", required=True)

    run = sub.add_parser("run", help="run retrieval evaluation")
    run.add_argument("--dataset", required=True)
    run.add_argument("--kbcli", default="kbcli")
    run.add_argument("--batch-bin", default=None, help="kbcli-batch binary path")
    run.add_argument("--out")
    run.add_argument("--profile", default=None, choices=PROFILES)
    run.add_argument("--embedder", default=None)
    run.add_argument("--top-k", type=int, default=10)
    run.add_argument("--translation", default=None)
    run.add_argument("--intent", default=None)
    run.add_argument("--answers", action="store_true")
    run.add_argument("--semantic", action="store_true", help="run DeepEval semantic metrics")
    run.add_argument("--workdir")
    run.add_argument("--reuse-index")
    run.add_argument("--force-reindex", action="store_true",
                     help="rebuild the cached index even if the fingerprint matches")
    run.add_argument("--lang", default="all", choices=("all", "zh", "en", "mixed"))
    run.add_argument("--source-is-docid", action="store_true")
    run.add_argument("--baseline")
    run.add_argument("--tolerance", type=float, default=0.0)
    run.set_defaults(func=cmd_run)

    matrix = sub.add_parser("matrix", help="run all three profiles in sequence")
    matrix.add_argument("--dataset", required=True)
    matrix.add_argument("--kbcli", default="kbcli")
    matrix.add_argument("--batch-bin", default=None, help="kbcli-batch binary path")
    matrix.add_argument("--out-dir")
    matrix.add_argument("--top-k", type=int, default=10)
    matrix.add_argument("--answers", action="store_true")
    matrix.add_argument("--semantic", action="store_true")
    matrix.add_argument("--force-reindex", action="store_true")
    matrix.add_argument("--lang", default="all", choices=("all", "zh", "en", "mixed"))
    matrix.add_argument("--source-is-docid", action="store_true")
    matrix.add_argument("--baseline")
    matrix.add_argument("--tolerance", type=float, default=0.0)
    matrix.set_defaults(func=cmd_matrix)

    base = sub.add_parser("baseline", help="create a baseline from a report")
    base.add_argument("--report", required=True)
    base.add_argument("--out", required=True)
    base.set_defaults(func=cmd_baseline)

    gate = sub.add_parser("gate", help="compare a report to a baseline")
    gate.add_argument("--report", required=True)
    gate.add_argument("--baseline", required=True)
    gate.add_argument("--tolerance", type=float, default=0.0)
    gate.set_defaults(func=cmd_gate)

    fetch = sub.add_parser("fetch", help="fetch a MIRACL subset")
    fetch.add_argument("--lang", choices=("zh", "en"), required=True)
    fetch.add_argument("--out", required=True)
    fetch.add_argument("--cache", default="/tmp/miracl-shards")
    fetch.add_argument("--limit-queries", type=int, default=0)
    fetch.add_argument("--max-shards", type=int, default=0)
    fetch.set_defaults(func=cmd_fetch)
    return parser


def main() -> int:
    parser = build_parser()
    args = parser.parse_args()
    try:
        return int(args.func(args))
    except (OSError, ValueError, RuntimeError, json.JSONDecodeError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
