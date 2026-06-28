"""The public ``apply`` entry point and the ``Sprout`` class.

Mirrors Java's ``Sprout.apply(Connection)``: the connection is **owned by the
caller**. Sprout runs each seed file in one transaction (commit on success,
rollback on the first FAILED entry, ``format.md`` §10) and never opens or closes
its own connection.

Transaction model (PEP 249 reality). PEP 249 has no portable autocommit toggle, so
the engine bounds each file's transaction with the guaranteed ``commit()`` /
``rollback()``. **Precondition (documented):** the caller passes a connection in
its default, non-autocommit transactional mode (the PEP 249 default). If the
caller has enabled driver autocommit, per-file atomicity cannot be guaranteed.
Every file ends in either ``commit()`` or ``rollback()`` — the engine never leaves
a dangling open transaction.
"""

from __future__ import annotations

from pathlib import Path
from typing import Any, Protocol, Sequence

from .dialect import Dialect, SQLiteDialect
from .executor import Executor
from .loader import SeedFile, load_from_content, load_from_directory
from .results import ApplyResult, FileResult
from .schema import validate_documents


class Connection(Protocol):
    """The PEP 249 connection surface the engine uses (caller-owned)."""

    def cursor(self) -> Any: ...
    def commit(self) -> None: ...
    def rollback(self) -> None: ...


class Sprout:
    """Configurable engine for repeated applies.

    Construction-time config (``dialect``, ``record_history``) lives here;
    per-call config (``force``, ``dry_run``, ``validate``) stays on ``apply``.
    """

    def __init__(
        self,
        *,
        dialect: Dialect | None = None,
        record_history: bool = True,
    ) -> None:
        self.dialect: Dialect = dialect if dialect is not None else SQLiteDialect()
        self.record_history = record_history

    def apply(
        self,
        connection: Connection,
        *,
        base_path: str | Path = "db/seed",
        force: bool = False,
        dry_run: bool = False,
        validate: bool = False,
    ) -> ApplyResult:
        """Apply all discovered seed files against the caller's connection."""
        files = load_from_directory(Path(base_path))
        if validate:
            _validate_directory(Path(base_path))
        return self._apply_files(connection, files, force=force, dry_run=dry_run)

    def apply_content(
        self,
        connection: Connection,
        file_names: Sequence[str],
        content_by_name: dict[str, bytes],
        *,
        force: bool = False,
        dry_run: bool = False,
        validate: bool = False,
    ) -> ApplyResult:
        """Apply seeds from an in-memory content map (used by the conformance harness).

        ``file_names`` carries manifest order for the topo-sort tie-break.
        """
        if validate:
            validate_documents(dict(content_by_name))
        files = load_from_content(list(file_names), dict(content_by_name))
        return self._apply_files(connection, files, force=force, dry_run=dry_run)

    # ---- internal ----

    def _apply_files(
        self,
        connection: Connection,
        files: list[SeedFile],
        *,
        force: bool,
        dry_run: bool,
    ) -> ApplyResult:
        executor = Executor(self.dialect, self.record_history)
        result = ApplyResult(files=[])
        if not files:
            return result

        # Create the metadata tables once, up-front, and commit so a later per-file
        # rollback cannot drop the DDL (format.md §11: created before any
        # checksum/history access). Mirrors Java's ensureSproutTables() /
        # Go's autocommit ensureMetadata.
        cur = connection.cursor()
        try:
            executor.ensure_metadata(cur)
        finally:
            cur.close()
        connection.commit()

        for sf in files:
            fr = self._apply_one_file(
                connection, executor, sf, force=force, dry_run=dry_run
            )
            result.files.append(fr)
        return result

    def _apply_one_file(
        self,
        connection: Connection,
        executor: Executor,
        sf: SeedFile,
        *,
        force: bool,
        dry_run: bool,
    ) -> FileResult:
        """Run one file in its own transaction (``format.md`` §10).

        On the first FAILED entry the file rolls back without writing the checksum.
        In dry-run mode the transaction is always rolled back and the checksum skip
        is bypassed.
        """
        cur = connection.cursor()
        try:
            # Checksum skip (§12), bypassed under force or dry-run.
            if not force and not dry_run:
                stored = executor.stored_checksum(cur, sf.name)
                if stored is not None and stored == sf.checksum:
                    connection.commit()
                    return FileResult(name=sf.name, success=True, skipped=True)

            entries, ok = executor.execute_entries(cur, sf)
            if not ok:
                # First FAILED entry: roll back, do not write checksum.
                connection.rollback()
                return FileResult(name=sf.name, success=False, entries=entries)

            if dry_run:
                connection.rollback()
                return FileResult(name=sf.name, success=True, entries=entries)

            executor.upsert_checksum(cur, sf.name, sf.checksum)
            connection.commit()
            return FileResult(name=sf.name, success=True, entries=entries)
        except Exception:
            connection.rollback()
            raise
        finally:
            cur.close()


def apply(
    connection: Connection,
    *,
    base_path: str | Path = "db/seed",
    dialect: Dialect | None = None,
    record_history: bool = True,
    force: bool = False,
    dry_run: bool = False,
    validate: bool = False,
) -> ApplyResult:
    """Apply all discovered seed files against the caller's connection.

    The one-call convenience: constructs a ``Sprout`` with the given construction
    config and calls it once. Mirrors Java's static-style ``Sprout.apply(conn)``.

    The ``connection`` is owned by the caller: Sprout runs each seed file in one
    transaction (commit on success, rollback on the first FAILED entry, ``format.md``
    §10) and never opens its own connection. The caller is expected to pass a
    connection in its default, non-autocommit mode (see module docstring).
    """
    engine = Sprout(dialect=dialect, record_history=record_history)
    return engine.apply(
        connection,
        base_path=base_path,
        force=force,
        dry_run=dry_run,
        validate=validate,
    )


def _validate_directory(base_path: Path) -> None:
    """Read the manifest + seed files and run JSON-Schema validation on them."""
    from .loader import read_manifest  # local import to avoid a cycle at module load

    manifest = base_path / "seeds.list"
    if not manifest.is_file():
        return
    file_names = read_manifest(manifest.read_bytes())
    content_by_name = {
        fn: (base_path / fn).read_bytes()
        for fn in file_names
        if (base_path / fn).is_file()
    }
    validate_documents(content_by_name)
