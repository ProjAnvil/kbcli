"""Deterministic retrieval metrics implemented as DeepEval custom metrics."""

from __future__ import annotations

import math
from typing import Any

from deepeval.metrics import BaseMetric
from deepeval.test_case import LLMTestCase, LLMTestCaseParams


class RankingMetric(BaseMetric):
    """Base class for metrics computed from ranked document IDs."""

    def __init__(self, threshold: float = 0.0, k: int = 10, ranked: dict[str, list[str]] | None = None):
        self.threshold = threshold
        self.k = k
        self.ranked = ranked or {}
        self.score = 0.0
        self.success = False
        self.reason = ""
        self.error: str | None = None
        self.include_reason = False
        self.strict_mode = False
        self.async_mode = False

    def _value(self, test_case: LLMTestCase) -> float:
        raise NotImplementedError

    def measure(self, test_case: LLMTestCase) -> float:
        try:
            self.score = self._value(test_case)
            self.success = self.is_successful()
            return self.score
        except Exception as exc:
            self.error = str(exc)
            raise

    async def a_measure(self, test_case: LLMTestCase) -> float:
        return self.measure(test_case)

    def is_successful(self) -> bool:
        if self.error is not None:
            return False
        return self.score >= self.threshold

    @property
    def __name__(self) -> str:
        return self.__class__.__name__


class RecallAtK(RankingMetric):
    def _value(self, test_case: LLMTestCase) -> float:
        qid = test_case.name or ""
        ranked = self.ranked.get(qid, [])[: self.k]
        relevant = set(test_case.context or [])
        if not relevant:
            return 0.0
        return sum(doc in relevant for doc in ranked) / len(relevant)


class HitRateAtK(RankingMetric):
    def _value(self, test_case: LLMTestCase) -> float:
        qid = test_case.name or ""
        ranked = self.ranked.get(qid, [])[: self.k]
        relevant = set(test_case.context or [])
        return float(any(doc in relevant for doc in ranked))


class MRRAtK(RankingMetric):
    def _value(self, test_case: LLMTestCase) -> float:
        qid = test_case.name or ""
        ranked = self.ranked.get(qid, [])[: self.k]
        relevant = set(test_case.context or [])
        for i, doc in enumerate(ranked, 1):
            if doc in relevant:
                return 1.0 / i
        return 0.0


class NDCGAtK(RankingMetric):
    def __init__(self, grades: dict[str, dict[str, int]] | None = None, **kwargs: Any):
        super().__init__(**kwargs)
        self.grades = grades or {}

    def _value(self, test_case: LLMTestCase) -> float:
        qid = test_case.name or ""
        ranked = self.ranked.get(qid, [])[: self.k]
        qrels = self.grades.get(qid, {})
        dcg = sum(
            (2 ** qrels.get(doc, 0) - 1) / math.log2(i + 1)
            for i, doc in enumerate(ranked, 1)
            if qrels.get(doc, 0) > 0
        )
        ideal = sorted((g for g in qrels.values() if g > 0), reverse=True)[: self.k]
        idcg = sum((2**g - 1) / math.log2(i + 1) for i, g in enumerate(ideal, 1))
        return dcg / idcg if idcg else 0.0


class LatencyP95Metric(BaseMetric):
    """Dataset-level latency gate. measure() aggregates all samples."""

    def __init__(self, threshold_ms: float = 500.0, samples: list[float] | None = None):
        self.threshold_ms = threshold_ms
        self.samples = samples or []
        self.threshold = threshold_ms / 1000.0
        self.score = 0.0
        self.success = False
        self.reason = ""
        self.error = None
        self.include_reason = False
        self.strict_mode = False
        self.async_mode = False

    def measure(self, test_case: LLMTestCase | None = None) -> float:
        ordered = sorted(self.samples)
        if not ordered:
            self.score = 0.0
        else:
            idx = min(int(len(ordered) * 0.95), len(ordered) - 1)
            p95 = ordered[idx]
            self.score = min(self.threshold_ms / p95, 1.0) if p95 else 1.0
        self.success = self.is_successful()
        return self.score

    async def a_measure(self, test_case: LLMTestCase | None = None) -> float:
        return self.measure(test_case)

    def is_successful(self) -> bool:
        if self.error is not None:
            return False
        if not self.samples:
            return False
        ordered = sorted(self.samples)
        idx = min(int(len(ordered) * 0.95), len(ordered) - 1)
        return ordered[idx] <= self.threshold_ms

    @property
    def __name__(self) -> str:
        return "LatencyP95"


# Exported so a future component-level evaluation can select specific fields.
EVALUATION_PARAMS = [
    LLMTestCaseParams.INPUT,
    LLMTestCaseParams.ACTUAL_OUTPUT,
    LLMTestCaseParams.RETRIEVAL_CONTEXT,
]
