"""Load evaluation settings from .env and build a clean subprocess environment."""

from __future__ import annotations

import os
from dataclasses import dataclass
from pathlib import Path

from dotenv import dotenv_values


@dataclass(frozen=True)
class Settings:
    """Runtime settings for one evaluation run."""

    kbcli: str
    dataset: Path
    out: Path
    top_k: int
    profile: str
    embedder: str
    answers: bool
    translation: str
    intent: str
    workdir: Path | None
    reuse_index: str | None
    force_reindex: bool
    source_is_docid: bool
    baseline: Path | None
    tolerance: float
    semantic: bool
    env: dict[str, str]

    def child_env(self, config_file: Path, index_file: Path | None = None) -> dict[str, str]:
        """Return the environment passed to every kbcli subprocess."""
        child = dict(os.environ)
        child.update(self.env)
        child["KBCLI_CONFIG_FILE"] = str(config_file)
        if index_file is not None:
            child["KBCLI_INDEX"] = str(index_file)
        return child


ENV_PREFIX = "KBCLI_"
JUDGE_KEYS = {
    "DEEPEVAL_API_KEY": "OPENAI_API_KEY",
    "DEEPEVAL_BASE_URL": "OPENAI_BASE_URL",
    "DEEPEVAL_MODEL": "DEEPEVAL_MODEL",
}


def load_env(root: Path) -> dict[str, str]:
    """Load .env with template values as defaults, real values winning."""
    merged: dict[str, str] = {}
    template = root / ".env.template"
    local = root / ".env"
    for path in (template, local):
        if path.is_file():
            for key, value in dotenv_values(path).items():
                if value not in (None, ""):
                    merged[key] = value
    return merged


def judge_env(settings: Settings) -> dict[str, str]:
    """Build an environment for the DeepEval judge model."""
    out = dict(os.environ)
    for source, target in JUDGE_KEYS.items():
        value = settings.env.get(source)
        if value:
            out[target] = value
    return out
