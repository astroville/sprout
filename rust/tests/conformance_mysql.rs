//! Live MySQL conformance harness — runs all 18 corpus cases against a real MySQL
//! server using the engine's [`MySqlDialect`] + `MysqlBackend`, diffing the same
//! four surfaces against the SAME `expected.yaml` as the SQLite runner, plus
//! second-apply idempotency.
//!
//! Connection: `SPROUT_MYSQL_DSN` (default
//! `mysql://root@127.0.0.1:3306/sprout_conformance_rust`). If the server is
//! unreachable the suite SKIPs cleanly rather than failing. In CI / the
//! certification environment the server is up and every case MUST pass.

#![cfg(feature = "mysql")]
#![allow(dead_code)]

use indexmap::IndexMap;
use mysql::consts::ColumnType;
use mysql::prelude::Queryable;
use mysql::{Conn, OptsBuilder, Params, Value as MyValue};
use serde_norway::Value as Yaml;
use sprout::db::mysql::MysqlBackend;
use sprout::{MySqlDialect, Sprout};
use std::sync::Arc;

include!("common/live_common.rs");

fn dsn() -> String {
    std::env::var("SPROUT_MYSQL_DSN")
        .unwrap_or_else(|_| "mysql://root@127.0.0.1:3306/sprout_conformance_rust".to_string())
}

/// Connect, or `None` if the server is unreachable (clean SKIP).
fn try_connect() -> Option<Conn> {
    let opts = match mysql::Opts::from_url(&dsn()) {
        Ok(o) => o,
        Err(e) => {
            eprintln!(
                "SKIP mysql conformance — bad SPROUT_MYSQL_DSN {} ({e})",
                dsn()
            );
            return None;
        }
    };
    match Conn::new(OptsBuilder::from_opts(opts)) {
        Ok(c) => Some(c),
        Err(e) => {
            eprintln!(
                "SKIP mysql conformance — cannot reach {} ({e}). Set SPROUT_MYSQL_DSN to certify.",
                dsn()
            );
            None
        }
    }
}

/// Entry point each generated per-case `#[test]` calls. Each case opens its own
/// connection (cheap against a local server), resets the schema, and runs one case.
/// If the server is unreachable the case SKIPs cleanly rather than failing.
fn run_one(case_name: &str) {
    let Some(mut conn) = try_connect() else {
        return;
    };
    let schema = std::fs::read_to_string(corpus_root().join("schema.mysql.sql"))
        .expect("read schema.mysql.sql");
    let stmts = split_statements(&schema);

    // Per-case isolation (parallel-safe): each case runs in its own fresh database
    // (`dialect-pg-mysql` recommended), so concurrent cases never collide on the
    // shared `_rust` database's tables.
    let db_name = format!("sprout_rust_case_{}", sanitize_ident(case_name));
    conn.query_drop(format!("DROP DATABASE IF EXISTS `{db_name}`"))
        .expect("drop case db");
    conn.query_drop(format!("CREATE DATABASE `{db_name}`"))
        .expect("create case db");
    conn.query_drop(format!("USE `{db_name}`"))
        .expect("use case db");

    run_case(&mut conn, &stmts, case_name);

    conn.query_drop(format!("DROP DATABASE IF EXISTS `{db_name}`"))
        .expect("drop case db (cleanup)");
}

include!(concat!(env!("OUT_DIR"), "/live_cases.rs"));

/// Sanitize a case dir name into a SQL-identifier-safe fragment.
fn sanitize_ident(name: &str) -> String {
    name.chars()
        .map(|c| if c.is_ascii_alphanumeric() { c } else { '_' })
        .collect()
}

fn run_case(conn: &mut Conn, schema_stmts: &[String], case_name: &str) {
    let case_dir = corpus_root().join("cases").join(case_name);
    let expected_yaml = parse_yaml_file(&case_dir.join("expected.yaml"));
    let expected = expected_yaml.as_mapping().expect("expected.yaml mapping");
    let manifest = read_manifest(&case_dir.join("seeds.list"));

    for stmt in schema_stmts {
        conn.query_drop(stmt).expect("load schema.mysql.sql");
    }

    if let Some(preload) = expected.get(Yaml::from("preload")) {
        apply_preload(conn, preload);
    }

    let engine = Sprout::new()
        .with_base_path(&case_dir)
        .with_dialect(Arc::new(MySqlDialect));
    let files = sprout::Loader::new(&case_dir)
        .load_files(&manifest)
        .expect("load seed files");

    let first = {
        let mut backend = MysqlBackend::new(conn);
        engine
            .apply_files_on(&mut backend, &files)
            .expect("first apply")
    };

    assert_outcomes(&first, expected.get(Yaml::from("outcomes")));
    assert_tables(expected.get(Yaml::from("tables")), |t| read_table(conn, t));
    assert_sprout_tables_exist(conn);
    assert_checksum(expected.get(Yaml::from("checksum")), &read_checksum(conn));
    assert_history(expected.get(Yaml::from("history")), read_history(conn));

    let tables_after = snapshot_all(conn, expected.get(Yaml::from("tables")));
    let checksum_after = read_checksum(conn);
    let history_after = {
        let mut h = read_history(conn);
        h.sort();
        h
    };

    let mode = second_apply_mode(expected);
    second_apply(&engine, conn, &files, &mode);

    assert_eq!(
        snapshot_all(conn, expected.get(Yaml::from("tables"))),
        tables_after,
        "[{case_name}] target tables changed after second apply ({mode})"
    );
    assert_eq!(
        read_checksum(conn),
        checksum_after,
        "[{case_name}] sprout_checksum changed after second apply"
    );
    let mut history_now = read_history(conn);
    history_now.sort();
    assert_eq!(
        history_now, history_after,
        "[{case_name}] sprout_history changed after second apply"
    );
    eprintln!("PASS mysql {case_name}");
}

fn second_apply(engine: &Sprout, conn: &mut Conn, files: &[sprout::SeedFile], mode: &str) {
    let mut backend = MysqlBackend::new(conn);
    if mode == "entries" {
        let report = engine
            .force_apply_files_on(&mut backend, files)
            .expect("force re-apply");
        for file in &report.files {
            for entry in &file.entries {
                assert_eq!(
                    entry.outcome,
                    sprout::Outcome::Skipped,
                    "second apply (entries) — entry {} {:?} must be SKIPPED",
                    entry.table,
                    entry.key
                );
            }
        }
    } else {
        let report = engine
            .apply_files_on(&mut backend, files)
            .expect("checksum re-apply");
        for file in &report.files {
            assert!(
                !file.success,
                "second apply (checksum) — file {} re-ran; only allowed if it previously FAILED",
                file.name
            );
        }
    }
}

// ---- MySQL reads ----

fn read_table(conn: &mut Conn, table: &str) -> Vec<DbRow> {
    let sql = format!("SELECT * FROM `{}`", table.to_ascii_lowercase());
    let rows: Vec<mysql::Row> = conn.query(&sql).expect("query target table");
    rows.iter().map(my_row_to_cells).collect()
}

fn my_row_to_cells(row: &mysql::Row) -> DbRow {
    let mut map = IndexMap::new();
    for (i, col) in row.columns_ref().iter().enumerate() {
        let name = col.name_str().to_ascii_lowercase();
        let cell = row
            .as_ref(i)
            .map_or(Cell::Null, |raw| my_cell(raw, col.column_type()));
        map.insert(name, cell);
    }
    map
}

fn my_cell(v: &MyValue, col_type: ColumnType) -> Cell {
    match v {
        MyValue::NULL => Cell::Null,
        MyValue::Int(i) => Cell::Int(*i),
        MyValue::UInt(u) => i64::try_from(*u).map_or_else(|_| Cell::Text(u.to_string()), Cell::Int),
        MyValue::Float(f) => Cell::Real(f64::from(*f)),
        MyValue::Double(f) => Cell::Real(*f),
        MyValue::Bytes(bytes) => {
            let s = String::from_utf8_lossy(bytes).into_owned();
            let is_decimal = matches!(
                col_type,
                ColumnType::MYSQL_TYPE_DECIMAL | ColumnType::MYSQL_TYPE_NEWDECIMAL
            );
            match (is_decimal, rust_decimal::Decimal::from_str(&s)) {
                (true, Ok(d)) => Cell::Decimal(d),
                _ => Cell::Text(s),
            }
        }
        other => Cell::Text(format!("{other:?}")),
    }
}

fn read_checksum(conn: &mut Conn) -> IndexMap<String, String> {
    let mut out = IndexMap::new();
    let rows: Vec<(String, String)> = conn
        .query("SELECT file_name, checksum FROM sprout_checksum")
        .expect("query sprout_checksum");
    for (name, checksum) in rows {
        out.insert(name, checksum);
    }
    out
}

fn read_history(conn: &mut Conn) -> Vec<String> {
    let rows: Vec<(String, String, String, String)> = conn
        .query("SELECT file_name, table_name, record_key, action FROM sprout_history")
        .expect("query sprout_history");
    rows.iter()
        .map(|(f, t, k, a)| history_row(f, t, k, a))
        .collect()
}

fn snapshot_all(conn: &mut Conn, expected: Option<&Yaml>) -> Vec<String> {
    let mut out = Vec::new();
    if let Some(tables) = expected.and_then(Yaml::as_mapping) {
        for (table_name, _) in tables {
            let table = table_name.as_str().expect("table name");
            out.extend(snapshot_rows(table, &read_table(conn, table)));
        }
    }
    out.sort();
    out
}

fn assert_sprout_tables_exist(conn: &mut Conn) {
    conn.query_drop("SELECT 1 FROM sprout_checksum LIMIT 1")
        .expect("sprout_checksum exists");
    conn.query_drop("SELECT 1 FROM sprout_history LIMIT 1")
        .expect("sprout_history exists");
}

fn apply_preload(conn: &mut Conn, preload: &Yaml) {
    use sprout::Dialect;
    let dialect = MySqlDialect;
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
            let params: Vec<MyValue> = m.values().map(yaml_to_my_value).collect();
            conn.exec_drop(&sql, Params::Positional(params))
                .expect("preload insert");
        }
    }
}

/// A preload YAML value -> a `mysql` param. A scale-preserving quoted decimal
/// string binds as its exact text so the DECIMAL column stores it precisely.
fn yaml_to_my_value(v: &Yaml) -> MyValue {
    match v {
        Yaml::Null => MyValue::NULL,
        Yaml::Bool(b) => MyValue::Int(i64::from(*b)),
        Yaml::Number(n) => {
            if let Some(i) = n.as_i64() {
                MyValue::Int(i)
            } else {
                MyValue::Double(n.as_f64().unwrap_or(0.0))
            }
        }
        Yaml::String(s) => MyValue::Bytes(s.clone().into_bytes()),
        other => MyValue::Bytes(yaml_str(Some(other)).into_bytes()),
    }
}
