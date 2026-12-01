"""Persistent index cache keyed by corpus and index-time settings."""

from __future__ import annotations

import hashlib
import json
import re
from pathlib import Path

from .config import Settings
from .dataset import Dataset


INDEX_KEYS = (
    "KBCLI_EMBEDDER",
    "KBCLI_EMBED_MODEL",
    "KBCLI_CHUNK_SIZE",
    "KBCLI_CHUNK_OVERLAP",
    "KBCLI_SECTION_SIZE",
    "KBCLI_CHUNK_STRATEGY",
)


def safe_name(value: str) -> str:
    return re.sub(r"[^A-Za-z0-9_.-]+", "_", value)


def cache_root(repo: Path, dataset: Dataset) -> Path:
    return repo / ".cache" / safe_name(dataset.name)


def fingerprint(dataset: Dataset, settings: Settings, kbcli_version: str) -> dict:
    digest = hashlib.sha256()
    for doc in dataset.corpus:
        payload = json.dumps(
            [str(doc.get("id", "")), str(doc.get("title", "")), str(doc.get("text", ""))],
            ensure_ascii=False,
        )
        digest.update(payload.encode("utf-8"))
        digest.update(b"\n")
    return {
        "corpus_sha256": digest.hexdigest(),
        "kbcli_version": kbcli_version.strip(),
        "index_settings": {key: settings.env.get(key, "") for key in INDEX_KEYS},
    }


def is_fresh(root: Path, expected: dict) -> bool:
    meta = root / "fingerprint.json"
    index = root / "index.kbvec"
    if not meta.is_file() or not index.is_file():
        return False
    try:
        actual = json.loads(meta.read_text(encoding="utf-8"))
    except (json.JSONDecodeError, OSError):
        return False
    return actual == expected


def write_fingerprint(root: Path, value: dict) -> None:
    root.mkdir(parents=True, exist_ok=True)
    (root / "fingerprint.json").write_text(
        json.dumps(value, indent=2, ensure_ascii=False), encoding="utf-8"
    )
