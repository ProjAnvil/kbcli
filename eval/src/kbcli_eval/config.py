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
    batch_bin: str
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
    lang: str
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


PROFILES = ("lite", "pro", "custom")
PROFILE_EMBEDDER = {"lite": "local", "pro": "rembed", "custom": "local"}


def resolve_settings_env(
    root: Path,
    profile: str | None,
    embedder: str | None,
    translation: str | None,
    intent: str | None,
) -> tuple[dict[str, str], str, str]:
    """Merge .env with explicit CLI values. CLI wins over file values.

    Return the merged environment, the resolved profile and embedder.
    """
    env = load_env(root)
    selected = profile or env.get("KBCLI_PROFILE") or "custom"
    if selected not in PROFILES:
        raise ValueError(f"unknown profile {selected!r}; want one of {', '.join(PROFILES)}")
    env["KBCLI_PROFILE"] = selected

    # An explicit --profile selects its tier embedder. Only keep an env
    # embedder when the profile came from the env itself or in custom mode.
    if selected == "custom":
        chosen_embedder = embedder or env.get("KBCLI_EMBEDDER") or PROFILE_EMBEDDER[selected]
    elif embedder is not None:
        chosen_embedder = embedder
    elif profile is not None:
        chosen_embedder = PROFILE_EMBEDDER[selected]
    else:
        chosen_embedder = env.get("KBCLI_EMBEDDER") or PROFILE_EMBEDDER[selected]
    env["KBCLI_EMBEDDER"] = chosen_embedder

    # A managed tier forces translation and rerank itself. Do not fight it;
    # only seed the custom tier, where the engine keeps manual choices.
    if selected == "custom":
        env.setdefault("KBCLI_QUERY_TRANSLATION", translation or "off")
        env.setdefault("KBCLI_INTENT_MODE", intent or "off")
    elif translation is not None:
        env["KBCLI_QUERY_TRANSLATION"] = translation
    elif intent is not None:
        env["KBCLI_INTENT_MODE"] = intent
    return env, selected, chosen_embedder


def judge_env(settings: Settings) -> dict[str, str]:
    """Build an environment for the DeepEval judge model."""
    out = dict(os.environ)
    for source, target in JUDGE_KEYS.items():
        value = settings.env.get(source)
        if value:
            out[target] = value
    return out
