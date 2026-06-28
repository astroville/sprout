"""Canonical-JSON ``record_key`` serialization (``format.md`` §11.2).

The ``record_key`` MUST be canonical JSON with keys in **key-declaration order**
(the same order as the WHERE clause, §9), with no insignificant whitespace, string
values double-quoted with JSON escaping, numbers in JSON numeric form.
"""

from __future__ import annotations

import json
from typing import Any


def record_key(identity: dict[str, Any]) -> str:
    """Serialize an identity dict to canonical JSON.

    ``identity`` MUST be built in key-declaration order; CPython dicts preserve
    insertion order (guaranteed since 3.7), and ``json.dumps`` with the default
    ``sort_keys=False`` then emits declaration order. The port MUST NOT pass the
    identity through any reordering (no ``sorted()``, no set round-trip).

    ``separators=(",", ":")`` strips insignificant whitespace.
    ``ensure_ascii=False`` keeps non-ASCII characters literal (matching the other
    engines, which emit UTF-8 directly rather than ``\\uXXXX`` escapes).
    """
    return json.dumps(identity, separators=(",", ":"), ensure_ascii=False)


__all__ = ["record_key"]
