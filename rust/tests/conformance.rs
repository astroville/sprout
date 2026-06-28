//! The Rust conformance harness — implements the language-neutral runner contract
//! in `/conformance/RUNNER.md` against in-memory SQLite.
//!
//! Each case under `../conformance/cases/` is run as its own `#[test]` (generated
//! at build time by `build.rs`, which writes one `#[test] fn` per case dir into
//! `$OUT_DIR/cases.rs`, included below). For each case: open a fresh
//! `:memory:` SQLite connection, execute `schema.sql`, optionally preload rows,
//! apply the seeds via the SQLite dialect, diff the four surfaces against
//! `expected.yaml`, then re-apply asserting idempotency per the case's mode.

#![cfg(feature = "sqlite")]

use indexmap::IndexMap;
use rust_decimal::Decimal;
use serde_norway::Value as Yaml;
use sprout::{ApplyReport, Outcome, Sprout, SqliteDialect, Value};
use std::path::{Path, PathBuf};
use std::str::FromStr;
use std::sync::Arc;

fn corpus_root() -> PathBuf {
    // Resolve relative to the crate (CARGO_MANIFEST_DIR/.. = repo root /rust/..).
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .parent()
        .expect("crate has a parent dir")
        .join("conformance")
}

/// Entry point each generated per-case test calls.
fn run_case(case_name: &str) {
    let corpus = corpus_root();
    let cases_root = corpus.join("cases");
    assert!(
        cases_root.is_dir(),
        "conformance corpus not found at {} — failing loudly rather than reporting 0 cases all-green",
        cases_root.display()
    );
    let case_dir = cases_root.join(case_name);
    assert!(
        case_dir.is_dir(),
        "case dir missing: {}",
        case_dir.display()
    );

    let schema_sql = std::fs::read_to_string(corpus.join("schema.sql")).expect("read schema.sql");

    let expected = parse_yaml_file(&case_dir.join("expected.yaml"));
    let expected = expected
        .as_mapping()
        .expect("expected.yaml root is a mapping");

    let manifest = read_manifest(&case_dir.join("seeds.list"));

    let mut conn = rusqlite::Connection::open_in_memory().expect("open :memory:");

    // 3.1 Fresh DB — schema.sql verbatim (NO metadata tables).
    conn.execute_batch(&schema_sql).expect("execute schema.sql");

    // 3.2 Preload (bypassing the engine).
    if let Some(preload) = expected.get(Yaml::from("preload")) {
        apply_preload(&conn, preload);
    }

    // Load seed files (engine discovery, topo-sort).
    let engine = Sprout::new()
        .with_base_path(&case_dir)
        .with_dialect(Arc::new(SqliteDialect));
    let files = sprout::Loader::new(&case_dir)
        .load_files(&manifest)
        .expect("load seed files");

    // 3.3 First apply.
    let first = engine.apply_files(&mut conn, &files).expect("first apply");

    // 3.4 Diff the four surfaces.
    assert_outcomes(&first, expected.get(Yaml::from("outcomes")));
    assert_tables(&conn, expected.get(Yaml::from("tables")));
    assert_sprout_tables_exist(&conn);
    assert_checksum(&conn, expected.get(Yaml::from("checksum")));
    assert_history(&conn, expected.get(Yaml::from("history")));

    // Snapshot post-first-apply state for the idempotency assertion.
    let tables_after = snapshot_tables(&conn, expected.get(Yaml::from("tables")));
    let checksum_after = snapshot_meta(&conn, "sprout_checksum", "file_name, checksum");
    let history_after = snapshot_meta(
        &conn,
        "sprout_history",
        "file_name, table_name, record_key, action",
    );

    // 3.5 Second apply (idempotency).
    let mode = expected
        .get(Yaml::from("second_apply"))
        .and_then(|v| v.as_str())
        .unwrap_or("checksum");
    second_apply(&engine, &mut conn, &files, mode);

    // 3.5 No state change.
    assert_eq!(
        snapshot_tables(&conn, expected.get(Yaml::from("tables"))),
        tables_after,
        "target tables changed after second apply ({mode})"
    );
    assert_eq!(
        snapshot_meta(&conn, "sprout_checksum", "file_name, checksum"),
        checksum_after,
        "sprout_checksum changed after second apply"
    );
    assert_eq!(
        snapshot_meta(
            &conn,
            "sprout_history",
            "file_name, table_name, record_key, action"
        ),
        history_after,
        "sprout_history changed after second apply (new history rows)"
    );
}

fn second_apply(
    engine: &Sprout,
    conn: &mut rusqlite::Connection,
    files: &[sprout::SeedFile],
    mode: &str,
) {
    if mode == "entries" {
        // Entry-level idempotency: bypass the checksum file-skip. Every entry SKIPPED.
        let report = engine
            .force_apply_files(conn, files)
            .expect("force re-apply");
        for file in &report.files {
            for entry in &file.entries {
                assert_eq!(
                    entry.outcome,
                    Outcome::Skipped,
                    "second apply (entries) — entry {} {:?} must be SKIPPED",
                    entry.table,
                    entry.key
                );
            }
        }
    } else {
        // Default checksum mode: a committed file is checksum-skipped (no result).
        // A file that FAILED on first apply never wrote a checksum, so it may
        // legitimately re-run — but it must re-run as success=false.
        let report = engine.apply_files(conn, files).expect("checksum re-apply");
        for file in &report.files {
            assert!(
                !file.success,
                "second apply (checksum) — file {} re-ran; it may only do so because it previously FAILED",
                file.name
            );
        }
    }
}

// ---- Surface 1: outcomes ----

fn assert_outcomes(report: &ApplyReport, expected: Option<&Yaml>) {
    let expected = expected
        .and_then(Yaml::as_sequence)
        .cloned()
        .unwrap_or_default();

    let mut actual: Vec<String> = Vec::new();
    for file in &report.files {
        for entry in &file.entries {
            actual.push(format!(
                "{}|{}|{}|{}",
                file.name,
                entry.table,
                canonical_key(&entry.key),
                entry.outcome.as_uppercase()
            ));
        }
    }

    let expected_norm: Vec<String> = expected
        .iter()
        .map(|e| {
            let m = e.as_mapping().expect("outcome row is a mapping");
            let key = m
                .get(Yaml::from("key"))
                .map(yaml_map_to_value_map)
                .unwrap_or_default();
            format!(
                "{}|{}|{}|{}",
                yaml_str(m.get(Yaml::from("file"))),
                yaml_str(m.get(Yaml::from("table"))),
                canonical_key(&key),
                yaml_str(m.get(Yaml::from("outcome")))
            )
        })
        .collect();

    assert_eq!(
        actual, expected_norm,
        "surface=outcomes (exact ordered sequence)"
    );
}

/// A stable, order-preserving rendering of an identity map for comparison.
fn canonical_key(key: &IndexMap<String, Value>) -> String {
    key.iter()
        .map(|(k, v)| format!("{}={}", k.to_ascii_lowercase(), value_display(v)))
        .collect::<Vec<_>>()
        .join(",")
}

fn value_display(v: &Value) -> String {
    match v {
        Value::Null => "null".to_string(),
        Value::Bool(b) => b.to_string(),
        Value::Int(i) => i.to_string(),
        Value::Float(f) => f.to_string(),
        Value::Decimal(d) => d.to_string(),
        Value::Str(s) => s.clone(),
        Value::FkRef(_) => "<fkref>".to_string(),
    }
}

// ---- Surface 2: tables ----

fn assert_tables(conn: &rusqlite::Connection, expected: Option<&Yaml>) {
    let Some(tables) = expected.and_then(Yaml::as_mapping) else {
        return;
    };
    for (table_name, rows) in tables {
        let table = table_name.as_str().expect("table name").to_string();
        let expected_rows = rows.as_sequence().cloned().unwrap_or_default();
        let expected_rows: Vec<IndexMap<String, CellExpect>> =
            expected_rows.iter().map(yaml_row_to_expect).collect();
        let db_rows = read_table(conn, &table);
        match_rows(&format!("table={table}"), &expected_rows, &db_rows);
    }
}

/// An expected cell value: a sentinel or a concrete comparable value.
#[derive(Debug, Clone)]
enum CellExpect {
    Auto,
    Present,
    Absent,
    Null,
    Num(Decimal),
    Str(String),
    Bool(bool),
}

impl CellExpect {
    fn is_sentinel(&self) -> bool {
        matches!(
            self,
            CellExpect::Auto | CellExpect::Present | CellExpect::Absent
        )
    }

    /// A stable sort key (never used for equality).
    fn sort_key(&self) -> String {
        match self {
            CellExpect::Null => " ".to_string(),
            CellExpect::Auto | CellExpect::Present | CellExpect::Absent => "\u{ffff}".to_string(),
            CellExpect::Num(d) => format!("N{}", d.normalize()),
            CellExpect::Str(s) => match Decimal::from_str(s) {
                Ok(d) => format!("N{}", d.normalize()),
                Err(_) => format!("S{s}"),
            },
            CellExpect::Bool(b) => format!("B{b}"),
        }
    }
}

fn yaml_to_cell_expect(v: &Yaml) -> CellExpect {
    match v {
        Yaml::Null => CellExpect::Null,
        Yaml::Bool(b) => CellExpect::Bool(*b),
        Yaml::Number(n) => CellExpect::Num(Decimal::from_str(&n.to_string()).expect("yaml number")),
        Yaml::String(s) => match s.as_str() {
            "$auto" => CellExpect::Auto,
            "$present" => CellExpect::Present,
            "$absent" => CellExpect::Absent,
            other => CellExpect::Str(other.to_string()),
        },
        other => CellExpect::Str(yaml_str(Some(other))),
    }
}

fn yaml_row_to_expect(row: &Yaml) -> IndexMap<String, CellExpect> {
    let mut out = IndexMap::new();
    if let Some(m) = row.as_mapping() {
        for (k, v) in m {
            out.insert(
                k.as_str().expect("column key").to_ascii_lowercase(),
                yaml_to_cell_expect(v),
            );
        }
    }
    out
}

/// A DB cell, read from rusqlite.
#[derive(Debug, Clone)]
enum Cell {
    Null,
    Int(i64),
    Real(f64),
    Text(String),
}

impl Cell {
    fn as_decimal(&self) -> Option<Decimal> {
        match self {
            Cell::Int(i) => Some(Decimal::from(*i)),
            Cell::Real(f) => Decimal::from_str(&f.to_string()).ok(),
            Cell::Text(s) => Decimal::from_str(s.trim()).ok(),
            Cell::Null => None,
        }
    }

    fn as_string(&self) -> Option<String> {
        match self {
            Cell::Null => None,
            Cell::Int(i) => Some(i.to_string()),
            Cell::Real(f) => Some(f.to_string()),
            Cell::Text(s) => Some(s.clone()),
        }
    }

    fn sort_key(&self) -> String {
        match self {
            Cell::Null => " ".to_string(),
            Cell::Int(i) => format!("N{}", Decimal::from(*i).normalize()),
            Cell::Real(f) => Decimal::from_str(&f.to_string())
                .map(|d| format!("N{}", d.normalize()))
                .unwrap_or_else(|_| format!("R{f}")),
            Cell::Text(s) => match Decimal::from_str(s) {
                Ok(d) => format!("N{}", d.normalize()),
                Err(_) => format!("S{s}"),
            },
        }
    }
}

fn read_table(conn: &rusqlite::Connection, table: &str) -> Vec<IndexMap<String, Cell>> {
    let dialect = SqliteDialect;
    use sprout::Dialect;
    let sql = format!(
        "SELECT * FROM {}",
        dialect.quote(&table.to_ascii_lowercase())
    );
    let mut stmt = conn.prepare(&sql).expect("prepare table read");
    let col_names: Vec<String> = stmt
        .column_names()
        .into_iter()
        .map(|c| c.to_ascii_lowercase())
        .collect();
    let mut rows_out = Vec::new();
    let mut rows = stmt.query([]).expect("query table");
    while let Some(row) = rows.next().expect("row") {
        let mut map = IndexMap::new();
        for (i, name) in col_names.iter().enumerate() {
            map.insert(name.clone(), read_cell(row, i));
        }
        rows_out.push(map);
    }
    rows_out
}

fn read_cell(row: &rusqlite::Row<'_>, i: usize) -> Cell {
    use rusqlite::types::ValueRef;
    match row.get_ref(i).expect("cell") {
        ValueRef::Null => Cell::Null,
        ValueRef::Integer(v) => Cell::Int(v),
        ValueRef::Real(v) => Cell::Real(v),
        ValueRef::Text(b) => Cell::Text(String::from_utf8_lossy(b).into_owned()),
        ValueRef::Blob(b) => Cell::Text(String::from_utf8_lossy(b).into_owned()),
    }
}

fn match_rows(
    surface: &str,
    expected: &[IndexMap<String, CellExpect>],
    db: &[IndexMap<String, Cell>],
) {
    assert_eq!(
        expected.len(),
        db.len(),
        "{surface} — expected {} rows, got {}",
        expected.len(),
        db.len()
    );

    // Sort cols = the asserted columns whose expected value is concrete (non-sentinel).
    let mut sort_cols: Vec<String> = Vec::new();
    for row in expected {
        for (k, v) in row {
            if !v.is_sentinel() && !sort_cols.contains(k) {
                sort_cols.push(k.clone());
            }
        }
    }

    let mut exp_sorted: Vec<&IndexMap<String, CellExpect>> = expected.iter().collect();
    let mut db_sorted: Vec<&IndexMap<String, Cell>> = db.iter().collect();
    exp_sorted.sort_by(|a, b| {
        for col in &sort_cols {
            let ka = a.get(col).map(CellExpect::sort_key).unwrap_or_default();
            let kb = b.get(col).map(CellExpect::sort_key).unwrap_or_default();
            match ka.cmp(&kb) {
                std::cmp::Ordering::Equal => continue,
                other => return other,
            }
        }
        std::cmp::Ordering::Equal
    });
    db_sorted.sort_by(|a, b| {
        for col in &sort_cols {
            let ka = a.get(col).map(Cell::sort_key).unwrap_or_default();
            let kb = b.get(col).map(Cell::sort_key).unwrap_or_default();
            match ka.cmp(&kb) {
                std::cmp::Ordering::Equal => continue,
                other => return other,
            }
        }
        std::cmp::Ordering::Equal
    });

    for (i, (exp, act)) in exp_sorted.iter().zip(db_sorted.iter()).enumerate() {
        for (col, expect) in exp.iter() {
            let actual = act.get(col);
            assert!(
                cell_matches(expect, actual, col, &db_sorted),
                "{surface} — row {i} column '{col}' mismatch\n  expected: {expect:?}\n  actual: {actual:?}\n  expected row: {exp:?}\n  actual row: {act:?}"
            );
        }
    }
}

fn cell_matches(
    expect: &CellExpect,
    actual: Option<&Cell>,
    col: &str,
    db_rows: &[&IndexMap<String, Cell>],
) -> bool {
    match expect {
        CellExpect::Auto => {
            // present + non-null + distinct across matched rows.
            matches!(actual, Some(c) if !matches!(c, Cell::Null)) && auto_distinct(col, db_rows)
        }
        CellExpect::Null => matches!(actual, Some(Cell::Null) | None),
        CellExpect::Present | CellExpect::Absent => true, // checksum-only sentinels
        CellExpect::Num(d) => actual.and_then(Cell::as_decimal).is_some_and(|a| a == *d),
        CellExpect::Str(s) => {
            // A numeric-looking expected string compares by value if the actual is numeric.
            if let Ok(d) = Decimal::from_str(s) {
                if let Some(actual) = actual {
                    if let Some(a) = actual.as_decimal() {
                        return a == d;
                    }
                }
            }
            actual.and_then(Cell::as_string).as_deref() == Some(s.as_str())
        }
        CellExpect::Bool(b) => {
            actual.and_then(Cell::as_decimal) == Some(Decimal::from(i64::from(*b)))
        }
    }
}

fn auto_distinct(col: &str, db_rows: &[&IndexMap<String, Cell>]) -> bool {
    let mut seen = Vec::new();
    for row in db_rows {
        match row.get(col) {
            None | Some(Cell::Null) => return false,
            Some(c) => {
                let key = c.sort_key();
                if seen.contains(&key) {
                    return false;
                }
                seen.push(key);
            }
        }
    }
    true
}

// ---- Surface 3: checksum ----

fn assert_checksum(conn: &rusqlite::Connection, expected: Option<&Yaml>) {
    let Some(expected) = expected.and_then(Yaml::as_sequence) else {
        return;
    };
    let mut by_name: IndexMap<String, String> = IndexMap::new();
    let mut stmt = conn
        .prepare("SELECT file_name, checksum FROM sprout_checksum")
        .expect("prepare checksum read");
    let mut rows = stmt.query([]).expect("query checksum");
    while let Some(row) = rows.next().expect("checksum row") {
        let name: String = row.get(0).expect("file_name");
        let checksum: String = row.get(1).expect("checksum");
        by_name.insert(name, checksum);
    }

    for e in expected {
        let m = e.as_mapping().expect("checksum row mapping");
        let file_name = yaml_str(m.get(Yaml::from("file_name")));
        let expected_checksum = yaml_str(m.get(Yaml::from("checksum")));
        match expected_checksum.as_str() {
            "$absent" => assert!(
                !by_name.contains_key(&file_name),
                "checksum surface — $absent for {file_name}, but a row exists"
            ),
            "$present" => {
                let v = by_name.get(&file_name).unwrap_or_else(|| {
                    panic!("checksum surface — $present for {file_name}, no row")
                });
                assert!(
                    v.len() == 32
                        && v.chars()
                            .all(|c| c.is_ascii_hexdigit() && !c.is_uppercase()),
                    "checksum surface — 32-char lowercase hex for {file_name}, got {v}"
                );
            }
            exact => assert_eq!(
                by_name.get(&file_name).map(String::as_str),
                Some(exact),
                "checksum surface — exact digest for {file_name}"
            ),
        }
    }
}

// ---- Surface 4: history ----

fn assert_history(conn: &rusqlite::Connection, expected: Option<&Yaml>) {
    let expected = expected
        .and_then(Yaml::as_sequence)
        .cloned()
        .unwrap_or_default();
    let mut expected_rows: Vec<String> = expected
        .iter()
        .map(|e| {
            let m = e.as_mapping().expect("history row mapping");
            format!(
                "{}|{}|{}|{}",
                yaml_str(m.get(Yaml::from("file_name"))),
                yaml_str(m.get(Yaml::from("table_name"))),
                yaml_str(m.get(Yaml::from("record_key"))),
                yaml_str(m.get(Yaml::from("action")))
            )
        })
        .collect();

    let mut actual_rows: Vec<String> = Vec::new();
    let mut stmt = conn
        .prepare("SELECT file_name, table_name, record_key, action FROM sprout_history")
        .expect("prepare history read");
    let mut rows = stmt.query([]).expect("query history");
    while let Some(row) = rows.next().expect("history row") {
        let f: String = row.get(0).expect("file_name");
        let t: String = row.get(1).expect("table_name");
        let k: String = row.get(2).expect("record_key");
        let a: String = row.get(3).expect("action");
        actual_rows.push(format!("{f}|{t}|{k}|{a}"));
    }

    expected_rows.sort();
    actual_rows.sort();
    assert_eq!(
        actual_rows, expected_rows,
        "surface=history (order-independent)"
    );
}

// ---- Preload (§3.2) ----

fn apply_preload(conn: &rusqlite::Connection, preload: &Yaml) {
    use sprout::Dialect;
    let dialect = SqliteDialect;
    let Some(tables) = preload.as_mapping() else {
        return;
    };
    for (table_name, rows) in tables {
        let table = table_name.as_str().expect("preload table name");
        let Some(rows) = rows.as_sequence() else {
            continue;
        };
        for row in rows {
            let Some(m) = row.as_mapping() else { continue };
            let cols: Vec<String> = m
                .keys()
                .map(|k| k.as_str().expect("preload col").to_ascii_lowercase())
                .collect();
            let col_sql = cols
                .iter()
                .map(|c| dialect.quote(c))
                .collect::<Vec<_>>()
                .join(", ");
            let placeholders = vec!["?"; cols.len()].join(", ");
            let sql = format!(
                "INSERT INTO {} ({col_sql}) VALUES ({placeholders})",
                dialect.quote(&table.to_ascii_lowercase())
            );
            let params: Vec<rusqlite::types::Value> = m.values().map(yaml_to_sql_param).collect();
            conn.execute(&sql, rusqlite::params_from_iter(params.iter()))
                .expect("preload insert");
        }
    }
}

/// A preload value -> a rusqlite param. A DECIMAL written as a scale-preserving
/// quoted string (e.g. "1300.00") is bound as a numeric (Real) so SQLite's
/// NUMERIC affinity stores a real number (RUNNER.md §3.2).
fn yaml_to_sql_param(v: &Yaml) -> rusqlite::types::Value {
    use rusqlite::types::Value as Sql;
    match v {
        Yaml::Null => Sql::Null,
        Yaml::Bool(b) => Sql::Integer(i64::from(*b)),
        Yaml::Number(n) => {
            if let Some(i) = n.as_i64() {
                Sql::Integer(i)
            } else {
                Sql::Real(n.as_f64().unwrap_or(0.0))
            }
        }
        Yaml::String(s) => {
            // Quoted scale-preserving decimal string -> numeric literal.
            if let Ok(d) = Decimal::from_str(s) {
                Sql::Real(d.to_string().parse::<f64>().unwrap_or(0.0))
            } else {
                Sql::Text(s.clone())
            }
        }
        other => Sql::Text(yaml_str(Some(other))),
    }
}

// ---- Idempotency snapshots ----

fn snapshot_tables(conn: &rusqlite::Connection, expected: Option<&Yaml>) -> Vec<String> {
    let mut out = Vec::new();
    if let Some(tables) = expected.and_then(Yaml::as_mapping) {
        for (table_name, _) in tables {
            let table = table_name.as_str().expect("table name");
            for row in read_table(conn, table) {
                // exclude id (surrogate) so $auto churn isn't compared; keep deterministic.
                let mut parts: Vec<String> = row
                    .iter()
                    .filter(|(k, _)| *k != "id")
                    .map(|(k, v)| format!("{k}={}", normalize_snapshot(v)))
                    .collect();
                parts.sort();
                out.push(format!("{table}:{}", parts.join(",")));
            }
        }
    }
    out.sort();
    out
}

fn snapshot_meta(conn: &rusqlite::Connection, table: &str, cols: &str) -> Vec<String> {
    let sql = format!("SELECT {cols} FROM {table}");
    let mut stmt = conn.prepare(&sql).expect("prepare meta snapshot");
    let n = cols.split(',').count();
    let mut out = Vec::new();
    let mut rows = stmt.query([]).expect("query meta");
    while let Some(row) = rows.next().expect("meta row") {
        let mut parts = Vec::new();
        for i in 0..n {
            parts.push(normalize_snapshot(&read_cell(row, i)));
        }
        out.push(parts.join("|"));
    }
    out.sort();
    out
}

fn normalize_snapshot(c: &Cell) -> String {
    match c {
        Cell::Null => " NULL".to_string(),
        _ => c
            .as_decimal()
            .map(|d| d.normalize().to_string())
            .unwrap_or_else(|| c.as_string().unwrap_or_default()),
    }
}

// ---- helpers ----

fn assert_sprout_tables_exist(conn: &rusqlite::Connection) {
    conn.query_row("SELECT 1 FROM sprout_checksum LIMIT 1", [], |_| Ok(()))
        .or_else(|e| match e {
            rusqlite::Error::QueryReturnedNoRows => Ok(()),
            other => Err(other),
        })
        .expect("sprout_checksum exists");
    conn.query_row("SELECT 1 FROM sprout_history LIMIT 1", [], |_| Ok(()))
        .or_else(|e| match e {
            rusqlite::Error::QueryReturnedNoRows => Ok(()),
            other => Err(other),
        })
        .expect("sprout_history exists");
}

fn parse_yaml_file(path: &Path) -> Yaml {
    let bytes = std::fs::read(path).unwrap_or_else(|e| panic!("read {}: {e}", path.display()));
    serde_norway::from_slice(&bytes).unwrap_or_else(|e| panic!("parse {}: {e}", path.display()))
}

fn read_manifest(path: &Path) -> Vec<String> {
    let text = std::fs::read_to_string(path).expect("read seeds.list");
    text.lines()
        .map(str::trim)
        .filter(|l| !l.is_empty() && !l.starts_with('#'))
        .map(str::to_string)
        .collect()
}

fn yaml_str(v: Option<&Yaml>) -> String {
    match v {
        None | Some(Yaml::Null) => String::new(),
        Some(Yaml::String(s)) => s.clone(),
        Some(Yaml::Bool(b)) => b.to_string(),
        Some(Yaml::Number(n)) => n.to_string(),
        Some(other) => serde_norway::to_string(other)
            .unwrap_or_default()
            .trim()
            .to_string(),
    }
}

/// Convert an `outcomes.key` YAML mapping into an identity `Value` map.
fn yaml_map_to_value_map(v: &Yaml) -> IndexMap<String, Value> {
    let mut out = IndexMap::new();
    if let Some(m) = v.as_mapping() {
        for (k, val) in m {
            out.insert(
                k.as_str().expect("key column").to_ascii_lowercase(),
                yaml_to_value(val),
            );
        }
    }
    out
}

fn yaml_to_value(v: &Yaml) -> Value {
    match v {
        Yaml::Null => Value::Null,
        Yaml::Bool(b) => Value::Bool(*b),
        Yaml::Number(n) => {
            if let Some(i) = n.as_i64() {
                Value::Int(i)
            } else {
                Value::Float(n.as_f64().unwrap_or(0.0))
            }
        }
        Yaml::String(s) => Value::Str(s.clone()),
        other => Value::Str(yaml_str(Some(other))),
    }
}

include!(concat!(env!("OUT_DIR"), "/cases.rs"));
