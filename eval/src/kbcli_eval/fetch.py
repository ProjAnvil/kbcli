"""Fetch a MIRACL subset by doc IDs referenced in dev qrels."""

from __future__ import annotations

import argparse
import gzip
import json
import sys
import urllib.request
from pathlib import Path

HF = "https://huggingface.co"
TOPICS_REPO = "miracl/miracl"
CORPUS_REPO = "miracl/miracl-corpus"
NO_PROXY = urllib.request.ProxyHandler({})


def http_get(url: str) -> bytes:
    opener = urllib.request.build_opener(NO_PROXY)
    with opener.open(url, timeout=120) as res:
        return res.read()


def shard_names(lang: str) -> list[str]:
    url = f"{HF}/api/datasets/{CORPUS_REPO}/tree/main?recursive=true"
    entries = json.loads(http_get(url).decode("utf-8"))
    prefix = f"miracl-corpus-v1.0-{lang}/"
    names = [
        e["path"][len(prefix):]
        for e in entries
        if e.get("path", "").startswith(prefix) and e["path"].endswith(".jsonl.gz")
    ]
    return sorted(names, key=lambda n: int(n.split("-")[1].split(".")[0]))


def read_tsv(data: bytes) -> list[list[str]]:
    return [line.split("\t") for line in data.decode("utf-8").splitlines() if line.strip()]


def load_qrels(lang: str) -> tuple[dict[str, str], dict[str, dict[str, int]]]:
    base = f"miracl-v1.0-{lang}"
    topics = read_tsv(http_get(
        f"{HF}/datasets/{TOPICS_REPO}/resolve/main/{base}/topics/topics.{base}-dev.tsv"
    ))
    queries = {qid: text for qid, text in topics}
    qrels_rows = read_tsv(http_get(
        f"{HF}/datasets/{TOPICS_REPO}/resolve/main/{base}/qrels/qrels.{base}-dev.tsv"
    ))
    qrels: dict[str, dict[str, int]] = {}
    for qid, _, docid, rel in qrels_rows:
        qrels.setdefault(qid, {})[docid] = int(rel)
    return queries, qrels


def extract(lang: str, docids: set[str], cache: Path, max_shards: int) -> tuple[dict, int]:
    found: dict[str, dict] = {}
    names = shard_names(lang)
    if max_shards > 0:
        names = names[:max_shards]
    for name in names:
        if len(found) >= len(docids):
            break
        path = cache / name
        if not path.is_file():
            print(f"download {name}", file=sys.stderr)
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(http_get(
                f"{HF}/datasets/{CORPUS_REPO}/resolve/main/miracl-corpus-v1.0-{lang}/{name}"
            ))
        with gzip.open(path, "rt", encoding="utf-8") as fh:
            for line in fh:
                doc = json.loads(line)
                docid = doc.get("docid", "")
                if docid in docids and docid not in found:
                    found[docid] = {
                        "id": docid,
                        "title": doc.get("title", ""),
                        "text": doc.get("text", ""),
                    }
        print(f"  {name}: total {len(found)}/{len(docids)}", file=sys.stderr)
    return found, len(names)


def write_dataset(out: Path, lang: str, queries: dict, qrels: dict, docs: dict, scanned: int) -> None:
    out.mkdir(parents=True, exist_ok=True)
    used = sorted({doc for rels in qrels.values() for doc in rels if doc in docs})
    (out / "corpus.jsonl").write_text(
        "".join(json.dumps(docs[d], ensure_ascii=False) + "\n" for d in used),
        encoding="utf-8",
    )
    (out / "queries.jsonl").write_text(
        "".join(
            json.dumps({
                "id": qid,
                "lang": lang,
                "type": "fact",
                "text": text,
            }, ensure_ascii=False) + "\n"
            for qid, text in queries.items()
            if any(doc in docs for doc in qrels.get(qid, {}))
        ),
        encoding="utf-8",
    )
    (out / "qrels.tsv").write_text(
        "".join(
            f"{qid}\t0\t{docid}\t{rel}\n"
            for qid, rels in qrels.items()
            for docid, rel in rels.items()
            if docid in docs
        ),
        encoding="utf-8",
    )
    (out / "manifest.json").write_text(
        json.dumps({
            "name": out.name,
            "version": "v1",
            "source": f"MIRACL v1.0 {lang} dev subset",
            "license": "Apache-2.0",
            "languages": [lang],
            "counts": {
                "docs": len(used),
                "queries": sum(1 for qid in queries if any(d in docs for d in qrels.get(qid, {}))),
                "qrels": sum(1 for rels in qrels.values() for d in rels if d in docs),
                "shards_scanned": scanned,
            },
        }, ensure_ascii=False, indent=2),
        encoding="utf-8",
    )


def main(argv: list[str] | None = None) -> int:
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--lang", choices=("zh", "en"), required=True)
    p.add_argument("--out", required=True, type=Path)
    p.add_argument("--cache", default=Path("/tmp/miracl-shards"), type=Path)
    p.add_argument("--limit-queries", type=int, default=0)
    p.add_argument("--max-shards", type=int, default=0)
    args = p.parse_args(argv)

    queries, qrels = load_qrels(args.lang)
    if args.limit_queries > 0:
        keep = set(list(queries)[: args.limit_queries])
        queries = {q: t for q, t in queries.items() if q in keep}
        qrels = {q: r for q, r in qrels.items() if q in keep}
    docids = {doc for rels in qrels.values() for doc in rels}
    docs, scanned = extract(args.lang, docids, args.cache, args.max_shards)
    if not docs:
        print("error: no documents extracted", file=sys.stderr)
        return 1
    write_dataset(args.out.resolve(), args.lang, queries, qrels, docs, scanned)
    print(f"wrote {args.out}: {len(docs)}/{len(docids)} docs, "
          f"{len(queries)} queries, {scanned} shards")
    return 0


if __name__ == "__main__":
    sys.exit(main())
