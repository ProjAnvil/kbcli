"""Compare a run report against a stored baseline."""

from __future__ import annotations

import json
from dataclasses import dataclass
from pathlib import Path


@dataclass(frozen=True)
class GateResult:
    ok: bool
    rows: list[dict]


def load_json(path: Path) -> dict:
    return json.loads(path.read_text(encoding="utf-8"))


def compare(report: dict, baseline: dict, tolerance: float) -> GateResult:
    thresholds = baseline.get("thresholds", {})
    rows: list[dict] = []
    ok = True
    for bucket, metrics in report.get("metrics", {}).items():
        for name, value in metrics.items():
            if not isinstance(value, (int, float)):
                continue
            key = f"{bucket}.{name}"
            if key not in thresholds:
                continue
            floor = float(thresholds[key]) - tolerance
            passed = value >= floor
            ok = ok and passed
            rows.append(
                {
                    "metric": key,
                    "value": round(float(value), 4),
                    "baseline": thresholds[key],
                    "floor": round(floor, 4),
                    "pass": passed,
                }
            )
    return GateResult(ok, rows)


def write_baseline(report: dict, path: Path) -> None:
    thresholds: dict[str, float] = {}
    for bucket, metrics in report.get("metrics", {}).items():
        for name, value in metrics.items():
            if isinstance(value, (int, float)) and name.startswith("recall_at_"):
                thresholds[f"{bucket}.{name}"] = float(value)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(
        json.dumps({"thresholds": thresholds}, indent=2, ensure_ascii=False),
        encoding="utf-8",
    )
