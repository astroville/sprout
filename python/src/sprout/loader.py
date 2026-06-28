"""Seed-file discovery, checksum, parsing, and topo-sort.

Realizes ``format.md`` §3 (file structure), §4 (entry shape), §12 (checksum),
and §13 (discovery & ordering). Parsing uses PyYAML ``safe_load``; CPython dicts
preserve insertion order, so document/declaration order is carried for free
(§9/§11/§13 require it).
"""

from __future__ import annotations

import enum
import hashlib
import re
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

import yaml

from .errors import SeedLoadError

_YAML_EXT_RE = re.compile(r"\.ya?ml$")


class Action(enum.Enum):
    """The parsed entry action; ``ensure_absent`` folds into ``DELETE``."""

    UPSERT = "upsert"
    CREATE = "create"
    DELETE = "delete"


@dataclass
class SeedEntry:
    """One parsed entry in document order."""

    table: str
    action: Action
    key_fields: list[str]  # identity column names, declaration order (empty for delete)
    data: dict[str, Any]  # column -> value, declaration order
    match: dict[str, Any]  # delete identity, declaration order


@dataclass
class SeedFile:
    """A parsed seed file. ``entries`` are in document order."""

    name: str
    checksum: str
    depends_on: list[str] = field(default_factory=list)
    entries: list[SeedEntry] = field(default_factory=list)


def derive_name(file_name: str) -> str:
    """Strip a trailing ``.yaml``/``.yml`` extension (``format.md`` §13.2)."""
    return _YAML_EXT_RE.sub("", file_name)


def checksum(raw: bytes) -> str:
    """MD5 over LF-normalized bytes, lowercase hex (``format.md`` §12).

    Computed on the **raw file bytes** before YAML parsing — never from
    re-serialized YAML, which would diverge from every other engine. CRLF and lone
    CR are converted to LF before hashing; no other byte is altered.
    """
    normalized = raw.replace(b"\r\n", b"\n").replace(b"\r", b"\n")
    return hashlib.md5(normalized).hexdigest()


def read_manifest(content: bytes) -> list[str]:
    """Parse ``seeds.list`` as UTF-8 lines (``format.md`` §13.1).

    Each line is trimmed; blank lines and lines whose first non-whitespace
    character is ``#`` are ignored; every other line is a filename.
    """
    result: list[str] = []
    for line in content.decode("utf-8").splitlines():
        trimmed = line.strip()
        if not trimmed or trimmed.startswith("#"):
            continue
        result.append(trimmed)
    return result


def load_from_content(
    file_names: list[str], content_by_name: dict[str, bytes]
) -> list[SeedFile]:
    """Parse raw seed-file bytes keyed by manifest filename, then topo-order them.

    This is the content-map entry point the conformance harness uses. ``file_names``
    gives manifest order for the deterministic tie-break (§13.4).
    """
    files_by_name: dict[str, SeedFile] = {}
    order: list[str] = []
    for file_name in file_names:
        if file_name not in content_by_name:
            raise SeedLoadError(f"sprout: content not provided for {file_name!r}")
        raw = content_by_name[file_name]
        name = derive_name(file_name)
        sf = _parse_seed_file(name, checksum(raw), raw)
        if name not in files_by_name:
            order.append(name)
        files_by_name[name] = sf
    return _resolve_dependency_order(order, files_by_name)


def load_from_directory(base_path: Path) -> list[SeedFile]:
    """Read the manifest and seed files from a directory.

    A missing manifest yields an empty list (a no-op apply, ``format.md`` §13.1).
    """
    manifest_path = base_path / "seeds.list"
    if not manifest_path.is_file():
        return []
    file_names = read_manifest(manifest_path.read_bytes())
    if not file_names:
        return []
    content_by_name: dict[str, bytes] = {}
    for file_name in file_names:
        seed_path = base_path / file_name
        if not seed_path.is_file():
            raise SeedLoadError(f"sprout: seed file not found: {file_name}")
        content_by_name[file_name] = seed_path.read_bytes()
    return load_from_content(file_names, content_by_name)


def _resolve_dependency_order(
    order: list[str], files_by_name: dict[str, SeedFile]
) -> list[SeedFile]:
    """Depth-first topological sort over ``dependsOn``, seeded in manifest order.

    Independent files keep manifest order (``format.md`` §13.4). A cycle or a
    missing ``dependsOn`` target is a hard error (§13.5).
    """
    result: list[SeedFile] = []
    visited: set[str] = set()
    visiting: set[str] = set()

    def visit(name: str) -> None:
        if name in visited:
            return
        if name in visiting:
            raise SeedLoadError(f"sprout: dependsOn cycle: {name}")
        sf = files_by_name.get(name)
        if sf is None:
            raise SeedLoadError(f"sprout: missing dependsOn target: {name}")
        visiting.add(name)
        for dep in sf.depends_on:
            visit(dep)
        visiting.discard(name)
        visited.add(name)
        result.append(sf)

    for name in order:
        visit(name)
    return result


def _parse_seed_file(name: str, sum_: str, raw: bytes) -> SeedFile:
    """Decode a seed file's bytes into ordered structures (``format.md`` §3)."""
    try:
        doc = yaml.safe_load(raw)
    except yaml.YAMLError as exc:
        raise SeedLoadError(f"sprout: parsing {name}: {exc}") from exc

    if doc is None:
        raise SeedLoadError(f"sprout: {name}: empty document")
    if not isinstance(doc, dict):
        raise SeedLoadError(f"sprout: {name}: root must be a mapping")

    sf = SeedFile(name=name, checksum=sum_)

    # Unknown top-level keys MUST be ignored (format.md §3.1).
    depends = doc.get("dependsOn")
    if depends is not None:
        if not isinstance(depends, list) or not all(isinstance(d, str) for d in depends):
            raise SeedLoadError(f"sprout: {name}: dependsOn must be a list of strings")
        sf.depends_on = list(depends)

    seed = doc.get("seed")
    if seed is None:
        raise SeedLoadError(f"sprout: {name}: seed is required")
    if not isinstance(seed, dict):
        raise SeedLoadError(f"sprout: {name}: seed must be a mapping")

    for table, entries_node in seed.items():
        if not isinstance(entries_node, list):
            raise SeedLoadError(
                f"sprout: {name}: seed table {table!r} must be a list of entries"
            )
        for entry_node in entries_node:
            sf.entries.append(_parse_entry(name, str(table), entry_node))
    return sf


def _parse_entry(name: str, table: str, node: Any) -> SeedEntry:
    """Parse one entry's fields (``format.md`` §4)."""
    if not isinstance(node, dict):
        raise SeedLoadError(f"sprout: {name}: entry in table {table!r} must be a mapping")

    key_node = node.get("key")
    action_str = node.get("action", "upsert")
    data = node.get("data") or {}
    match = node.get("match") or {}

    if not isinstance(data, dict):
        raise SeedLoadError(f"sprout: {name} table {table!r}: data must be a mapping")
    if not isinstance(match, dict):
        raise SeedLoadError(f"sprout: {name} table {table!r}: match must be a mapping")

    # action matching is case-insensitive (format.md §4.1.4). An unknown action is a
    # load-time hard error (§4.1.6).
    if not isinstance(action_str, str):
        raise SeedLoadError(f"sprout: {name} table {table!r}: action must be a string")
    folded = action_str.lower()
    if folded == "upsert":
        action = Action.UPSERT
    elif folded == "create":
        action = Action.CREATE
    elif folded in ("delete", "ensure_absent"):
        action = Action.DELETE
    else:
        raise SeedLoadError(
            f"sprout: unknown action {action_str!r} in table {table!r}"
        )

    key_fields: list[str] = []
    if action != Action.DELETE:
        key_fields = _parse_key(table, key_node)

    return SeedEntry(
        table=table,
        action=action,
        key_fields=key_fields,
        data=dict(data),
        match=dict(match),
    )


def _parse_key(table: str, key_node: Any) -> list[str]:
    """Return the identity column names.

    ``key`` MUST be a string or a list of strings; anything else is a load-time
    hard error (``format.md`` §4.1.1). A YAML ``bool`` is a subclass of ``int`` but
    is rejected here because ``isinstance(True, str)`` is ``False``.
    """
    if key_node is None:
        raise SeedLoadError(f"sprout: bad key type (table {table!r}): key is missing")
    if isinstance(key_node, str):
        return [key_node]
    if isinstance(key_node, list):
        for item in key_node:
            if not isinstance(item, str):
                raise SeedLoadError(
                    f"sprout: bad key type (table {table!r}): list contains a non-string"
                )
        return list(key_node)
    raise SeedLoadError(f"sprout: bad key type (table {table!r})")
