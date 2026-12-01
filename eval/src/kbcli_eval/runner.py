"""Drive kbcli headless commands and capture ranked results."""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

from . import cache as cache_mod
from .config import Settings
from .dataset import Dataset, Query, materialize


@dataclass
class QueryResult:
    id: str
    query: str
    lang: str
    type: str
    ranked: list[str]
    answer: str
    intent: str
    degraded: bool
    translation_applied: bool
    latency_ms: float
    retrieval_context: list[str]
    raw_hits: list[dict] = field(default_factory=list)


@dataclass
class RunResult:
    dataset: str
    kbcli_version: str
    results: list[QueryResult]
    workdir: Path


def log(msg: str) -> None:
    print(msg, file=sys.stderr)


def run_command(cmd: list[str], env: dict[str, str], stdin: str | None = None) -> str:
    proc = subprocess.run(cmd, env=env, input=stdin, capture_output=True, text=True)
    if proc.returncode != 0:
        raise RuntimeError(
            f"command failed ({proc.returncode}): {' '.join(cmd)}\n{proc.stderr.strip()}"
        )
    return proc.stdout


def parse_hits(raw: str) -> list[dict]:
    """Parse the batch runner's JSONL output."""
    return [json.loads(line) for line in raw.splitlines() if line.strip()]


def rank_docids(hits: list[dict], mapping: dict[str, str], source_is_docid: bool) -> list[str]:
    seen: set[str] = set()
    ranked: list[str] = []
    for hit in hits:
        source = str(hit.get("source", ""))
        base = os.path.basename(source)
        docid = Path(base).stem if source_is_docid else mapping.get(base)
        if not docid or docid in seen:
            continue
        seen.add(docid)
        ranked.append(docid)
    return ranked


def make_workdir(settings: Settings) -> tuple[Path, bool]:
    if settings.workdir is not None:
        path = settings.workdir.resolve()
        path.mkdir(parents=True, exist_ok=True)
        return path, False
    return Path(tempfile.mkdtemp(prefix="kbcli-eval-")), True


def execute(dataset: Dataset, settings: Settings) -> RunResult:
    work, temporary = make_workdir(settings)
    config_file = work / "config.yaml"
    child_env = settings.child_env(config_file)

    version = run_command([settings.kbcli, "version"], child_env).strip()

    corpus_dir = work / "corpus"
    if settings.reuse_index:
        index = Path(settings.reuse_index).resolve()
        cache_dir = index.parent
        corpus_dir.mkdir(parents=True, exist_ok=True)
        manifest = cache_dir / "manifest.json"
        if manifest.is_file():
            mapping = json.loads(manifest.read_text(encoding="utf-8"))
        else:
            mapping = {
                f"{i:06d}.md": str(doc.get("id", i))
                for i, doc in enumerate(dataset.corpus)
            }
            manifest.write_text(
                json.dumps(mapping, ensure_ascii=False, indent=2), encoding="utf-8"
            )
    else:
        cache_dir = cache_mod.cache_root(Path(__file__).resolve().parents[2], dataset)
        corpus_dir = cache_dir / "documents"
        mapping = materialize(dataset, corpus_dir)
        index = cache_dir / "index.kbvec"
        expected = cache_mod.fingerprint(dataset, settings, version)
        fresh = cache_mod.is_fresh(cache_dir, expected) and not settings.force_reindex
        if not fresh:
            run_command(
                [settings.kbcli, "index", str(corpus_dir), "--out", str(index), "--yes"],
                child_env,
            )
            cache_mod.write_fingerprint(cache_dir, expected)
    queries = [q for q in dataset.queries if q.id in dataset.qrels]
    payload = "".join(
        json.dumps({"id": q.id, "text": q.text, "answer": settings.answers},
                   ensure_ascii=False) + "\n"
        for q in queries
    )
    batch_env = settings.child_env(config_file, index)
    batch_env["KBCLI_TOP_K"] = str(settings.top_k)
    raw = run_command(
        [settings.batch_bin, str(corpus_dir)],
        env=batch_env,
        stdin=payload,
    )
    by_id = {r.get("id", ""): r for r in parse_hits(raw)}
    results: list[QueryResult] = []
    for query in queries:
        row = by_id.get(query.id, {})
        hits = row.get("hits", [])
        ranked = rank_docids(hits, mapping, settings.source_is_docid)
        if row.get("error"):
            log(f"warning: {query.id}: {row['error']}")
        results.append(
            QueryResult(
                id=query.id,
                query=query.text,
                lang=query.lang,
                type=query.type,
                ranked=ranked,
                answer=str(row.get("answer", "")),
                intent=str(row.get("intent", "")),
                degraded=bool(row.get("degraded", False)),
                translation_applied=bool(row.get("translated", False)),
                latency_ms=float(row.get("latency_ms", 0.0)),
                retrieval_context=[str(h.get("body", "")) for h in hits[: settings.top_k]],
                raw_hits=hits[: settings.top_k],
            )
        )

    (cache_dir / "manifest.json").write_text(
        json.dumps(mapping, ensure_ascii=False, indent=2), encoding="utf-8"
    )
    if temporary:
        shutil.rmtree(work, ignore_errors=True)
    return RunResult(dataset.name, version, results, work)
