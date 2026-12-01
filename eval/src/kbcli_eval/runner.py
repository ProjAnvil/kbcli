"""Drive kbcli headless commands and capture ranked results."""

from __future__ import annotations

import json
import os
import shutil
import subprocess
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


def run_command(cmd: list[str], env: dict[str, str]) -> str:
    proc = subprocess.run(cmd, env=env, capture_output=True, text=True)
    if proc.returncode != 0:
        raise RuntimeError(
            f"command failed ({proc.returncode}): {' '.join(cmd)}\n{proc.stderr.strip()}"
        )
    return proc.stdout


def parse_hits(raw: str) -> list[dict]:
    payload = json.loads(raw)
    if isinstance(payload, list):
        return payload
    if isinstance(payload, dict):
        for key in ("result", "hits", "results"):
            value = payload.get(key)
            if isinstance(value, list):
                return value
    raise ValueError("unexpected search --json shape")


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

    if settings.reuse_index:
        index = Path(settings.reuse_index).resolve()
        cache_dir = index.parent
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
    results: list[QueryResult] = []
    for query in dataset.queries:
        if query.id not in dataset.qrels:
            continue
        start = time.perf_counter()
        search_env = dict(child_env)
        raw = run_command(
            [
                settings.kbcli,
                "search",
                "--json",
                "--index",
                str(index),
                "--top-k",
                str(settings.top_k),
                query.text,
            ],
            search_env,
        )
        latency = (time.perf_counter() - start) * 1000
        hits = parse_hits(raw)
        ranked = rank_docids(hits, mapping, settings.source_is_docid)

        answer = ""
        intent = ""
        degraded = False
        translated = False
        if settings.answers:
            payload = json.loads(
                run_command(
                    [settings.kbcli, "ask", "--json", "--index", str(index), query.text],
                    child_env,
                )
            )
            answer = str(payload.get("answer", ""))
            intent = str(payload.get("intent", ""))
            degraded = bool(payload.get("degraded", False))
            translated = bool(payload.get("translation_applied", False))

        results.append(
            QueryResult(
                id=query.id,
                query=query.text,
                lang=query.lang,
                type=query.type,
                ranked=ranked,
                answer=answer,
                intent=intent,
                degraded=degraded,
                translation_applied=translated,
                latency_ms=latency,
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
