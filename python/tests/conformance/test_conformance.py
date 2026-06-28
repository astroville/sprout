"""Pytest entry point for the shared ``/conformance`` corpus.

One parametrized test per case directory; the test body delegates to ``run_case``
(``runner.py``), which implements the language-neutral RUNNER.md contract.
"""

from __future__ import annotations

from pathlib import Path

import pytest

from .runner import discover_cases, run_case

_CASES = discover_cases()


@pytest.mark.parametrize("case_dir", _CASES, ids=[p.name for p in _CASES])
def test_conformance_case(case_dir: Path) -> None:
    run_case(case_dir)
