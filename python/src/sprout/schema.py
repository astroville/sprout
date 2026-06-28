"""Optional JSON-Schema pre-validation gate (off by default).

When ``apply(..., validate=True)`` is set, each parsed seed document is validated
against ``/spec/seed-file.schema.json`` via the ``jsonschema`` library *before*
execution; a violation raises ``SeedLoadError`` (load-time, aborts before any DB
write). ``jsonschema`` is an optional dependency (the ``validate`` extra), so this
module imports it lazily.
"""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any

import yaml

from .errors import SeedLoadError

# /spec/seed-file.schema.json relative to this file: python/src/sprout/ -> repo root.
_SCHEMA_PATH = (
    Path(__file__).resolve().parents[3] / "spec" / "seed-file.schema.json"
)


def validate_documents(content_by_name: dict[str, bytes]) -> None:
    """Validate each seed document against the seed-file JSON Schema.

    Raises ``SeedLoadError`` on the first violation, or if ``jsonschema`` is not
    installed, or if the schema file is missing.
    """
    try:
        import jsonschema  # type: ignore[import-untyped]  # optional dependency, lazy import
    except ImportError as exc:  # pragma: no cover - exercised only without the extra
        raise SeedLoadError(
            "sprout: validate=True requires the 'validate' extra (pip install "
            "sprout-seed[validate])"
        ) from exc

    if not _SCHEMA_PATH.is_file():
        raise SeedLoadError(f"sprout: seed-file schema not found at {_SCHEMA_PATH}")
    schema: Any = json.loads(_SCHEMA_PATH.read_text(encoding="utf-8"))

    for file_name, raw in content_by_name.items():
        doc = yaml.safe_load(raw)
        try:
            jsonschema.validate(instance=doc, schema=schema)
        except jsonschema.ValidationError as exc:
            raise SeedLoadError(
                f"sprout: {file_name} failed schema validation: {exc.message}"
            ) from exc
