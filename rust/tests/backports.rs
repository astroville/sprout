//! Targeted unit tests for the five corrected behaviors plus the FK-resolution
//! and value-model paths, independent of the conformance corpus (spec Validation).

#![cfg(feature = "sqlite")]

use indexmap::IndexMap;
use sprout::{checksum, Outcome, Sprout, SqliteDialect, Value};
use std::sync::Arc;

/// A fresh in-memory DB loaded with the conformance schema (reused so the
/// reserved-word `"order"` table and the mixed-case `"userName"` column exist).
fn fresh_db() -> rusqlite::Connection {
    let conn = rusqlite::Connection::open_in_memory().unwrap();
    let schema = std::fs::read_to_string(
        std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join("../conformance/schema.sql"),
    )
    .unwrap();
    conn.execute_batch(&schema).unwrap();
    conn
}

fn engine_at(dir: &std::path::Path) -> (Sprout, Vec<sprout::SeedFile>) {
    let manifest = std::fs::read_to_string(dir.join("seeds.list")).unwrap();
    let names: Vec<String> = manifest
        .lines()
        .map(str::trim)
        .filter(|l| !l.is_empty() && !l.starts_with('#'))
        .map(str::to_string)
        .collect();
    let files = sprout::Loader::new(dir).load_files(&names).unwrap();
    let engine = Sprout::new()
        .with_base_path(dir)
        .with_dialect(Arc::new(SqliteDialect));
    (engine, files)
}

/// Write a single-file seed dir to a temp location and return its path.
fn write_seed_dir(name: &str, yaml: &str) -> std::path::PathBuf {
    let dir = std::env::temp_dir().join(format!("sprout-backport-{name}-{}", std::process::id()));
    std::fs::create_dir_all(&dir).unwrap();
    std::fs::write(dir.join("V01_seed.yaml"), yaml).unwrap();
    std::fs::write(dir.join("seeds.list"), "V01_seed.yaml\n").unwrap();
    dir
}

#[test]
fn case_folding_username_converges_to_skipped() {
    // userName (mixed case) against column "userName"; second force-apply SKIPPED.
    let dir = write_seed_dir(
        "userName",
        "seed:\n  account:\n    - key: email\n      data:\n        email: a@x.com\n        userName: alice\n",
    );
    let (engine, files) = engine_at(&dir);
    let mut conn = fresh_db();

    let first = engine.apply_files(&mut conn, &files).unwrap();
    assert_eq!(first.files[0].entries[0].outcome, Outcome::Inserted);

    // Force re-apply (bypass checksum) — the mixed-case key must fold and SKIP.
    let second = engine.force_apply_files(&mut conn, &files).unwrap();
    assert_eq!(
        second.files[0].entries[0].outcome,
        Outcome::Skipped,
        "userName must fold and converge to SKIPPED, not spuriously UPDATE"
    );
}

#[test]
fn decimal_value_equality_skips() {
    let dir = write_seed_dir(
        "decimal",
        "seed:\n  product:\n    - key: code\n      data:\n        code: widget\n        name: Widget\n        price: 1300\n",
    );
    let (engine, files) = engine_at(&dir);
    let mut conn = fresh_db();
    // Preload price 1300.00 directly.
    conn.execute(
        "INSERT INTO product (code, name, price) VALUES ('widget', 'Widget', 1300.00)",
        [],
    )
    .unwrap();

    let report = engine.apply_files(&mut conn, &files).unwrap();
    assert_eq!(
        report.files[0].entries[0].outcome,
        Outcome::Skipped,
        "1300 vs stored 1300.00 must be value-equal -> SKIPPED"
    );
}

#[test]
fn reserved_word_table_and_column_insert_under_always_quote() {
    // "order" table with "select" column — bare identifiers would fail to parse.
    let dir = write_seed_dir(
        "reserved",
        "seed:\n  order:\n    - key: code\n      data:\n        code: o1\n        select: chosen\n",
    );
    let (engine, files) = engine_at(&dir);
    let mut conn = fresh_db();
    let report = engine.apply_files(&mut conn, &files).unwrap();
    assert_eq!(report.files[0].entries[0].outcome, Outcome::Inserted);

    let stored: String = conn
        .query_row(
            "SELECT \"select\" FROM \"order\" WHERE code = 'o1'",
            [],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(stored, "chosen");
}

#[test]
fn crlf_and_lf_checksum_identical() {
    assert_eq!(checksum(b"a: 1\nb: 2\n"), checksum(b"a: 1\r\nb: 2\r\n"));
}

#[test]
fn missing_fk_row_fails_and_rolls_back_file() {
    // Two entries: a category insert, then a product with a missing FK -> FAILED.
    let dir = write_seed_dir(
        "fkmiss",
        "seed:\n  category:\n    - key: code\n      data:\n        code: electronics\n        name: Electronics\n  product:\n    - key: code\n      data:\n        code: laptop\n        name: Laptop\n        category:\n          code: missing\n",
    );
    let (engine, files) = engine_at(&dir);
    let mut conn = fresh_db();
    let report = engine.apply_files(&mut conn, &files).unwrap();
    let file = &report.files[0];
    assert!(!file.success);
    assert_eq!(file.entries[0].outcome, Outcome::Inserted);
    assert_eq!(file.entries[1].outcome, Outcome::Failed);

    // Rollback: the category insert is gone, checksum not written.
    let cat_count: i64 = conn
        .query_row("SELECT count(*) FROM category", [], |r| r.get(0))
        .unwrap();
    assert_eq!(cat_count, 0, "category insert must roll back with the file");
    let ck_count: i64 = conn
        .query_row(
            "SELECT count(*) FROM sprout_checksum WHERE file_name = 'V01_seed'",
            [],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(ck_count, 0, "failed file must not write a checksum");
}

#[test]
fn missing_key_field_fails_entry() {
    // composite key but data omits tenant_id -> entry FAILED -> file rollback.
    let dir = write_seed_dir(
        "missingkey",
        "seed:\n  membership:\n    - key: [tenant_id, code]\n      data:\n        code: x\n        role: admin\n",
    );
    let (engine, files) = engine_at(&dir);
    let mut conn = fresh_db();
    let report = engine.apply_files(&mut conn, &files).unwrap();
    assert_eq!(report.files[0].entries[0].outcome, Outcome::Failed);
    assert!(!report.files[0].success);
}

#[test]
fn unknown_action_is_load_error() {
    let dir = write_seed_dir(
        "badaction",
        "seed:\n  category:\n    - key: code\n      action: frobnicate\n      data:\n        code: x\n        name: X\n",
    );
    let names = vec!["V01_seed.yaml".to_string()];
    let err = sprout::Loader::new(&dir).load_files(&names).unwrap_err();
    assert!(
        matches!(err, sprout::Error::UnknownAction { .. }),
        "got {err:?}"
    );
}

#[test]
fn bad_key_type_is_load_error() {
    let dir = write_seed_dir(
        "badkey",
        "seed:\n  category:\n    - key: { col: code }\n      data:\n        code: x\n        name: X\n",
    );
    let names = vec!["V01_seed.yaml".to_string()];
    let err = sprout::Loader::new(&dir).load_files(&names).unwrap_err();
    assert!(
        matches!(err, sprout::Error::InvalidKeyType { .. }),
        "got {err:?}"
    );
}

#[test]
fn dependency_cycle_is_load_error() {
    let dir = std::env::temp_dir().join(format!("sprout-cycle-{}", std::process::id()));
    std::fs::create_dir_all(&dir).unwrap();
    std::fs::write(
        dir.join("A.yaml"),
        "dependsOn: [B]\nseed:\n  category:\n    - key: code\n      data: { code: a, name: A }\n",
    )
    .unwrap();
    std::fs::write(
        dir.join("B.yaml"),
        "dependsOn: [A]\nseed:\n  category:\n    - key: code\n      data: { code: b, name: B }\n",
    )
    .unwrap();
    std::fs::write(dir.join("seeds.list"), "A.yaml\nB.yaml\n").unwrap();

    let names = vec!["A.yaml".to_string(), "B.yaml".to_string()];
    let err = sprout::Loader::new(&dir).load_files(&names).unwrap_err();
    assert!(
        matches!(err, sprout::Error::DependencyCycle { .. }),
        "got {err:?}"
    );
}

#[test]
fn record_key_canonical_json_single_and_composite() {
    // Verified at the engine level via history rows.
    let dir = write_seed_dir(
        "rk",
        "seed:\n  membership:\n    - key: [tenant_id, code]\n      data:\n        tenant_id: acme\n        code: y\n        role: viewer\n",
    );
    let (engine, files) = engine_at(&dir);
    let mut conn = fresh_db();
    engine.apply_files(&mut conn, &files).unwrap();
    let rk: String = conn
        .query_row(
            "SELECT record_key FROM sprout_history WHERE table_name = 'membership'",
            [],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(rk, r#"{"tenant_id":"acme","code":"y"}"#);
}

#[test]
fn missing_manifest_is_noop_not_error() {
    let dir = std::env::temp_dir().join(format!("sprout-nomanifest-{}", std::process::id()));
    std::fs::create_dir_all(&dir).unwrap();
    let files = sprout::Loader::new(&dir).load().unwrap();
    assert!(files.is_empty());
}

#[test]
fn create_leaves_existing_untouched() {
    // create where a row exists -> SKIPPED, existing name preserved.
    let dir = write_seed_dir(
        "create",
        "seed:\n  category:\n    - key: code\n      action: create\n      data:\n        code: electronics\n        name: Different Name\n",
    );
    let (engine, files) = engine_at(&dir);
    let mut conn = fresh_db();
    conn.execute(
        "INSERT INTO category (code, name) VALUES ('electronics', 'Gaming Laptop')",
        [],
    )
    .unwrap();
    let report = engine.apply_files(&mut conn, &files).unwrap();
    assert_eq!(report.files[0].entries[0].outcome, Outcome::Skipped);
    let name: String = conn
        .query_row(
            "SELECT name FROM category WHERE code = 'electronics'",
            [],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(
        name, "Gaming Laptop",
        "create must not touch the existing row"
    );
}

#[test]
fn history_disabled_writes_no_rows_but_still_commits() {
    let dir = write_seed_dir(
        "nohist",
        "seed:\n  category:\n    - key: code\n      data:\n        code: x\n        name: X\n",
    );
    let manifest = vec!["V01_seed.yaml".to_string()];
    let files = sprout::Loader::new(&dir).load_files(&manifest).unwrap();
    let engine = Sprout::new()
        .with_base_path(&dir)
        .with_dialect(Arc::new(SqliteDialect))
        .with_history(false);
    let mut conn = fresh_db();
    engine.apply_files(&mut conn, &files).unwrap();

    let inserted: i64 = conn
        .query_row("SELECT count(*) FROM category", [], |r| r.get(0))
        .unwrap();
    assert_eq!(inserted, 1);
    let hist: i64 = conn
        .query_row("SELECT count(*) FROM sprout_history", [], |r| r.get(0))
        .unwrap();
    assert_eq!(hist, 0, "history disabled -> no sprout_history rows");
}

#[test]
fn non_scalar_fk_criterion_fails_entry() {
    // category: { parent: { code: x } } — a non-scalar criterion -> FAILED.
    let mut data = IndexMap::new();
    let mut inner = IndexMap::new();
    inner.insert("parent".to_string(), Value::FkRef(IndexMap::new()));
    data.insert("category".to_string(), Value::FkRef(inner));
    // Exercised end-to-end via YAML instead:
    let dir = write_seed_dir(
        "nonscalarfk",
        "seed:\n  product:\n    - key: code\n      data:\n        code: laptop\n        name: Laptop\n        category:\n          parent:\n            code: x\n",
    );
    let (engine, files) = engine_at(&dir);
    let mut conn = fresh_db();
    let report = engine.apply_files(&mut conn, &files).unwrap();
    assert_eq!(
        report.files[0].entries[0].outcome,
        Outcome::Failed,
        "non-scalar FK criterion must FAIL the entry"
    );
    let _ = data; // silence unused
}
