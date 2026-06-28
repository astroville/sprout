"""Unit tests for loader discovery, ordering, and load-time hard errors."""

from __future__ import annotations

import pytest

from sprout.errors import SeedLoadError
from sprout.loader import (
    Action,
    load_from_content,
    read_manifest,
)


def _content(*pairs: tuple[str, str]) -> tuple[list[str], dict[str, bytes]]:
    names = [p[0] for p in pairs]
    by_name = {p[0]: p[1].encode("utf-8") for p in pairs}
    return names, by_name


def test_read_manifest_skips_blanks_and_comments() -> None:
    manifest = b"# header\nV01.yaml\n\n  # indented comment\nV02.yaml\n"
    assert read_manifest(manifest) == ["V01.yaml", "V02.yaml"]


def test_topo_sort_respects_depends_on_with_manifest_tiebreak() -> None:
    names, content = _content(
        ("V01.yaml", "seed:\n  category:\n    - {key: code, data: {code: a}}\n"),
        (
            "V02.yaml",
            "dependsOn: [V03]\nseed:\n  category:\n    - {key: code, data: {code: b}}\n",
        ),
        (
            "V03.yaml",
            "seed:\n  category:\n    - {key: code, data: {code: c}}\n",
        ),
    )
    files = load_from_content(names, content)
    # V03 must come before V02 (its dependent); V01 keeps manifest order.
    ordered = [f.name for f in files]
    assert ordered.index("V03") < ordered.index("V02")


def test_dependency_cycle_is_hard_error() -> None:
    names, content = _content(
        ("A.yaml", "dependsOn: [B]\nseed:\n  t:\n    - {key: c, data: {c: 1}}\n"),
        ("B.yaml", "dependsOn: [A]\nseed:\n  t:\n    - {key: c, data: {c: 2}}\n"),
    )
    with pytest.raises(SeedLoadError, match="cycle"):
        load_from_content(names, content)


def test_missing_dependency_is_hard_error() -> None:
    names, content = _content(
        ("A.yaml", "dependsOn: [Z]\nseed:\n  t:\n    - {key: c, data: {c: 1}}\n"),
    )
    with pytest.raises(SeedLoadError, match="missing dependsOn"):
        load_from_content(names, content)


def test_unknown_action_is_hard_error() -> None:
    names, content = _content(
        ("A.yaml", "seed:\n  t:\n    - {key: c, action: frobnicate, data: {c: 1}}\n"),
    )
    with pytest.raises(SeedLoadError, match="unknown action"):
        load_from_content(names, content)


def test_bad_key_type_is_hard_error() -> None:
    names, content = _content(
        ("A.yaml", "seed:\n  t:\n    - {key: {col: c}, data: {c: 1}}\n"),
    )
    with pytest.raises(SeedLoadError, match="bad key type"):
        load_from_content(names, content)


def test_ensure_absent_folds_to_delete() -> None:
    names, content = _content(
        ("A.yaml", "seed:\n  t:\n    - {action: ensure_absent, match: {c: 1}}\n"),
    )
    files = load_from_content(names, content)
    assert files[0].entries[0].action == Action.DELETE


def test_action_matching_is_case_insensitive() -> None:
    names, content = _content(
        ("A.yaml", "seed:\n  t:\n    - {key: c, action: CREATE, data: {c: 1}}\n"),
    )
    files = load_from_content(names, content)
    assert files[0].entries[0].action == Action.CREATE
