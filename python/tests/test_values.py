"""Unit tests for value-based equality (``format.md`` §6)."""

from __future__ import annotations

from decimal import Decimal

import pytest

from sprout.values import as_decimal, values_equal


@pytest.mark.parametrize(
    "old,new,expected",
    [
        # both null -> equal (§6.1)
        (None, None, True),
        # one null -> change (§6.2)
        (None, "x", False),
        ("x", None, False),
        # both numeric, value-equal across scale (§6.3) — the case 13 bug-catcher
        (Decimal("1300.00"), 1300, True),
        (1300.0, 1300, True),
        (Decimal("1300.00"), Decimal("1300"), True),
        (1299.99, Decimal("1299.99"), True),  # Decimal(str(float)) rule
        (1300, 1301, False),
        # numeric vs string -> never equal (§6.4, no coercion)
        ("1300", 1300, False),
        (1300, "1300", False),
        # both strings -> exact (§6.5)
        ("alice", "alice", True),
        ("alice", "Alice", False),
        # bool is non-numeric (§6.6); bool is a subclass of int but excluded first
        (True, True, True),
        (True, 1, False),
        (False, 0, False),
    ],
)
def test_values_equal(old: object, new: object, expected: bool) -> None:
    assert values_equal(old, new) is expected


def test_as_decimal_excludes_bool() -> None:
    assert as_decimal(True) is None
    assert as_decimal(False) is None


def test_as_decimal_float_uses_str_form() -> None:
    # Decimal(1299.99) would carry a binary tail; Decimal(str(1299.99)) does not.
    assert as_decimal(1299.99) == Decimal("1299.99")


def test_as_decimal_string_is_not_numeric() -> None:
    # §6.4: a stored text value never folds into a number.
    assert as_decimal("1300") is None
