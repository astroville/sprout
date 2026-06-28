"""Value-based equality and numeric normalization (``format.md`` §6).

The change detector compares each resolved field's new value (from YAML) against
the existing stored value (from the DB cursor). §6 mandates **value-based**
numeric equality: ``1300`` == ``1300.00`` == ``1.3e3``. We realize this by
normalizing each side to ``decimal.Decimal`` and comparing by value.
"""

from __future__ import annotations

from decimal import Decimal, InvalidOperation
from typing import Any


def as_decimal(v: Any) -> Decimal | None:
    """Normalize a numeric-bearing value to a value-comparable ``Decimal``.

    Returns ``None`` when ``v`` is not a number. ``bool`` is excluded **first**
    because ``bool`` is a subclass of ``int`` in Python — ``True`` must never be
    coerced to ``Decimal(1)`` (``format.md`` §6.6 treats it as a non-numeric
    scalar). A ``str`` is **not** numeric here: the §6.4 numeric-vs-string boundary
    forbids cross-type coercion, so a stored text value never folds into a number.
    """
    if isinstance(v, bool):
        return None
    if isinstance(v, int):
        return Decimal(v)
    if isinstance(v, float):
        # str() first to avoid binary-float artifacts: Decimal(1299.99) carries a
        # long binary tail and would never compare equal to Decimal("1299.99").
        return Decimal(str(v))
    if isinstance(v, Decimal):
        return v
    return None


def values_equal(old: Any, new: Any) -> bool:
    """Realize ``format.md`` §6 value-based equality for change detection.

    1. both ``None``               -> equal
    2. exactly one ``None``        -> change
    3. both numeric               -> compare by value (scale-insensitive)
    4. exactly one numeric        -> never equal (no numeric/string coercion)
    5. both strings               -> exact string equality
    6. other scalars              -> equality by value
    """
    if old is None and new is None:
        return True
    if old is None or new is None:
        return False

    old_num = as_decimal(old)
    new_num = as_decimal(new)
    if old_num is not None and new_num is not None:
        return old_num == new_num
    if (old_num is None) != (new_num is None):
        # Exactly one side is numeric -> never equal (§6.4).
        return False

    # Neither side is numeric: exact value equality (str==str, bool==bool, ...).
    return bool(old == new)


__all__ = ["as_decimal", "values_equal", "InvalidOperation"]
