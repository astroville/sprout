# sprout (Python)

A native Python implementation of the [Sprout](../spec/format.md) seeding engine:
a YAML database-seeding library that an application calls **at startup** to apply
its seed files against the application's **own** DB-API 2.0 (PEP 249) connection.

Sprout never opens or closes a connection — the caller owns it. The engine
implements the corrected `format.md` semantics (value-based numeric equality §6,
lowercase-both-sides case-folding §7, canonical-JSON `record_key` §11, LF-normalized
checksum §12, always-quote identifiers §14) and is certified against the shared
[`/conformance`](../conformance) corpus.

## Usage

```python
import sqlite3
import sprout

conn = sqlite3.connect("app.db")          # the app's own connection
sprout.apply(conn, base_path="db/seed")   # apply discovered seed files
```

`apply()` discovers `seeds.list` under `base_path`, topo-sorts the named files by
`dependsOn`, and runs **each file in its own transaction** (commit on success,
rollback on the first FAILED entry). Pass a connection in its default,
non-autocommit transactional mode (the PEP 249 default) so per-file atomicity
holds.

### API

```python
sprout.apply(
    connection,                 # PEP 249 — caller-owned, never opened by Sprout
    *,
    base_path="db/seed",
    dialect=None,               # default: SQLiteDialect()
    record_history=True,
    force=False,                # bypass the checksum skip (re-run all entries)
    dry_run=False,              # run the pipeline, persist nothing
    validate=False,             # optional JSON-Schema pre-validation (extra)
) -> ApplyResult
```

`Sprout(dialect=..., record_history=...)` holds construction-time config for
repeated `.apply(connection)` calls.

## Layout

```
src/sprout/
  __init__.py    # public surface: apply(), Sprout, Outcome, dialect, errors
  api.py         # apply() entry point + Sprout class + per-file transaction
  loader.py      # discovery (seeds.list), checksum, YAML parse, topo-sort   (§3, §12, §13)
  executor.py    # FK resolution, change detection, DML, history             (§5–§11)
  values.py      # value-based equality + Decimal normalization              (§6, §7)
  records.py     # canonical-JSON record_key                                 (§11)
  dialect.py     # Dialect protocol + SQLiteDialect (quote/placeholder/paramstyle/DDL)
  schema.py      # optional jsonschema pre-validation gate
  errors.py      # SproutError hierarchy
```

## Paramstyle

PEP 249 drivers disagree on the bind placeholder. Every placeholder is routed
through `dialect.placeholder(i)`; the engine never writes a literal `?`. The
`dialect.paramstyle()` member governs the params **container**: qmark/format take a
sequence, named/pyformat take a mapping. `SQLiteDialect` ships qmark (`?`). Adding
Postgres/MySQL later is additive.

## Development

```sh
python -m venv .venv
.venv/bin/pip install -e '.[test]'
.venv/bin/pytest          # unit tests + 18 conformance cases
```
