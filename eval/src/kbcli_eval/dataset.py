"""Read the standard IR dataset trio and materialize it for kbcli indexing."""

from __future__ import annotations

import json
import re
from dataclasses import dataclass
from pathlib import Path


@dataclass(frozen=True)
class Query:
    id: str
    text: str
    lang: str
    type: str
    reference: str = ""


@dataclass(frozen=True)
class Dataset:
    name: str
    corpus: list[dict]
    queries: list[Query]
    qrels: dict[str, dict[str, int]]
    root: Path


def detect_lang(text: str) -> str:
    cjk = sum("\u4e00" <= ch <= "\u9fff" for ch in text)
    latin = sum(ch.isascii() and ch.isalpha() for ch in text)
    if cjk and latin:
        return "mixed"
    return "zh" if cjk else "en"


def read_jsonl(path: Path) -> list[dict]:
    rows: list[dict] = []
    with path.open(encoding="utf-8") as fh:
        for line_no, line in enumerate(fh, 1):
            line = line.strip()
            if not line:
                continue
            try:
                rows.append(json.loads(line))
            except json.JSONDecodeError as exc:
                raise ValueError(f"{path}:{line_no}: {exc}") from exc
    return rows


def read_qrels(path: Path) -> dict[str, dict[str, int]]:
    qrels: dict[str, dict[str, int]] = {}
    with path.open(encoding="utf-8") as fh:
        for line_no, line in enumerate(fh, 1):
            parts = line.split()
            if not parts:
                continue
            if len(parts) != 4:
                raise ValueError(f"{path}:{line_no}: expected 4 fields")
            qid, _, docid, rel = parts
            qrels.setdefault(qid, {})[docid] = int(rel)
    return qrels


def load(path: Path) -> Dataset:
    path = path.resolve()
    for name in ("corpus.jsonl", "queries.jsonl", "qrels.tsv"):
        if not (path / name).is_file():
            raise FileNotFoundError(f"missing {path / name}")
    corpus = read_jsonl(path / "corpus.jsonl")
    queries: list[Query] = []
    for row in read_jsonl(path / "queries.jsonl"):
        text = str(row.get("text", "")).strip()
        if not text:
            continue
        queries.append(
            Query(
                id=str(row.get("id", "")),
                text=text,
                lang=str(row.get("lang") or detect_lang(text)),
                type=str(row.get("type", "fact")),
                reference=str(row.get("reference", "")),
            )
        )
    return Dataset(path.name, corpus, queries, read_qrels(path / "qrels.tsv"), path)


def materialize(dataset: Dataset, corpus_dir: Path) -> dict[str, str]:
    """Write one markdown file per document; return filename -> docid."""
    corpus_dir.mkdir(parents=True, exist_ok=True)
    mapping: dict[str, str] = {}
    for i, doc in enumerate(dataset.corpus):
        docid = str(doc.get("id", i))
        title = str(doc.get("title", "")).strip()
        text = str(doc.get("text", "")).strip()
        filename = f"d{i:06d}.md"
        body = f"# {title}\n\n{text}\n" if title else f"{text}\n"
        (corpus_dir / filename).write_text(body, encoding="utf-8")
        mapping[filename] = docid
    return mapping


def bundle_dir(dataset: Dataset) -> Path:
    """Root directory holding the documents to index."""
    return dataset.root / "documents"


def safe_name(value: str) -> str:
    return re.sub(r"[^A-Za-z0-9_.-]+", "_", value)
