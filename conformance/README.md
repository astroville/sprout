# conformance

Shared conformance corpus — fixtures, SQLite schema, expected-state files, and
the language-neutral runner contract. Authored by the `conformance-suite` spec.

Every engine runs this identical suite to prove it implements the format spec
correctly. Fixtures are LF-normalized (see root `.gitattributes`) so the
seed-file checksums are byte-stable across platforms.
