//! Live Postgres conformance harness — runs all 18 corpus cases against a real
//! Postgres server using the engine's [`PostgresDialect`] + `PostgresBackend`,
//! diffing the same four surfaces against the SAME `expected.yaml` as the SQLite
//! runner, plus second-apply idempotency.
//!
//! Connection: `SPROUT_PG_DSN` (default
//! `postgres://bwheeler@localhost:5432/sprout_conformance_rust`). If the server is
//! unreachable the suite SKIPs cleanly (prints and returns) rather than failing, so
//! a dev box without Postgres still runs the SQLite gate. In CI / the certification
//! environment the server is up and every case MUST pass.

#![cfg(feature = "postgres")]
#![allow(dead_code)]

use indexmap::IndexMap;
use postgres::types::Type;
use postgres::{Client, NoTls};
use serde_norway::Value as Yaml;
use sprout::db::postgres::PostgresBackend;
use sprout::{PostgresDialect, Sprout};
use std::sync::Arc;

include!("common/live_common.rs");

fn dsn() -> String {
    std::env::var("SPROUT_PG_DSN").unwrap_or_else(|_| {
        "postgres://bwheeler@localhost:5432/sprout_conformance_rust".to_string()
    })
}

/// Connect, or `None` if the server is unreachable (clean SKIP).
fn try_connect() -> Option<Client> {
    match Client::connect(&dsn(), NoTls) {
        Ok(c) => Some(c),
        Err(e) => {
            eprintln!(
                "SKIP postgres conformance — cannot reach {} ({e}). Set SPROUT_PG_DSN to certify.",
                dsn()
            );
            None
        }
    }
}

/// Entry point each generated per-case `#[test]` calls. Each case opens its own
/// connection (cheap against a local server), resets the schema, and runs one case
/// — fresh-schema-per-case isolation (`dialect-pg-mysql` recommended). If the
/// server is unreachable the case SKIPs cleanly rather than failing.
fn run_one(case_name: &str) {
    let Some(mut client) = try_connect() else {
        return;
    };
    let schema = std::fs::read_to_string(corpus_root().join("schema.postgres.sql"))
        .expect("read schema.postgres.sql");
    let stmts = split_statements(&schema);

    // Per-case isolation (parallel-safe): each case runs in its own fresh schema
    // (`dialect-pg-mysql` recommended). The engine-created metadata tables and the
    // target tables all live in this schema; dropped at the end.
    let schema_name = format!("sprout_rust_case_{}", sanitize_ident(case_name));
    client
        .batch_execute(&format!("DROP SCHEMA IF EXISTS \"{schema_name}\" CASCADE"))
        .expect("drop case schema");
    client
        .batch_execute(&format!("CREATE SCHEMA \"{schema_name}\""))
        .expect("create case schema");
    client
        .batch_execute(&format!("SET search_path TO \"{schema_name}\""))
        .expect("set search_path");

    run_case(&mut client, &stmts, case_name);

    client
        .batch_execute(&format!("DROP SCHEMA IF EXISTS \"{schema_name}\" CASCADE"))
        .expect("drop case schema (cleanup)");
}

include!(concat!(env!("OUT_DIR"), "/live_cases.rs"));

/// Sanitize a case dir name into a SQL-identifier-safe fragment.
fn sanitize_ident(name: &str) -> String {
    name.chars()
        .map(|c| if c.is_ascii_alphanumeric() { c } else { '_' })
        .collect()
}

fn run_case(client: &mut Client, schema_stmts: &[String], case_name: &str) {
    let case_dir = corpus_root().join("cases").join(case_name);
    let expected_yaml = parse_yaml_file(&case_dir.join("expected.yaml"));
    let expected = expected_yaml.as_mapping().expect("expected.yaml mapping");
    let manifest = read_manifest(&case_dir.join("seeds.list"));

    for stmt in schema_stmts {
        client
            .batch_execute(stmt)
            .expect("load schema.postgres.sql");
    }

    // Preload (direct SQL, bypassing the engine).
    if let Some(preload) = expected.get(Yaml::from("preload")) {
        apply_preload(client, preload);
    }

    let engine = Sprout::new()
        .with_base_path(&case_dir)
        .with_dialect(Arc::new(PostgresDialect));
    let files = sprout::Loader::new(&case_dir)
        .load_files(&manifest)
        .expect("load seed files");

    // First apply.
    let first = {
        let mut backend = PostgresBackend::new(client);
        engine
            .apply_files_on(&mut backend, &files)
            .expect("first apply")
    };

    assert_outcomes(&first, expected.get(Yaml::from("outcomes")));
    assert_tables(expected.get(Yaml::from("tables")), |t| {
        read_table(client, t)
    });
    assert_sprout_tables_exist(client);
    assert_checksum(expected.get(Yaml::from("checksum")), &read_checksum(client));
    assert_history(expected.get(Yaml::from("history")), read_history(client));

    // Snapshot for the idempotency assertion.
    let tables_after = snapshot_all(client, expected.get(Yaml::from("tables")));
    let checksum_after = read_checksum(client);
    let history_after = {
        let mut h = read_history(client);
        h.sort();
        h
    };

    // Second apply.
    let mode = second_apply_mode(expected);
    second_apply(&engine, client, &files, &mode);

    assert_eq!(
        snapshot_all(client, expected.get(Yaml::from("tables"))),
        tables_after,
        "[{case_name}] target tables changed after second apply ({mode})"
    );
    assert_eq!(
        read_checksum(client),
        checksum_after,
        "[{case_name}] sprout_checksum changed after second apply"
    );
    let mut history_now = read_history(client);
    history_now.sort();
    assert_eq!(
        history_now, history_after,
        "[{case_name}] sprout_history changed after second apply"
    );
    eprintln!("PASS postgres {case_name}");
}

fn second_apply(engine: &Sprout, client: &mut Client, files: &[sprout::SeedFile], mode: &str) {
    let mut backend = PostgresBackend::new(client);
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

// ---- Postgres reads ----

fn read_table(client: &mut Client, table: &str) -> Vec<DbRow> {
    let sql = format!("SELECT * FROM \"{}\"", table.to_ascii_lowercase());
    let rows = client.query(&sql, &[]).expect("query target table");
    rows.iter().map(pg_row_to_cells).collect()
}

fn pg_row_to_cells(row: &postgres::Row) -> DbRow {
    let mut map = IndexMap::new();
    for (i, col) in row.columns().iter().enumerate() {
        map.insert(
            col.name().to_ascii_lowercase(),
            pg_cell(row, i, col.type_()),
        );
    }
    map
}

fn pg_cell(row: &postgres::Row, i: usize, ty: &Type) -> Cell {
    match *ty {
        Type::INT8 => row.get::<_, Option<i64>>(i).map_or(Cell::Null, Cell::Int),
        Type::INT4 => row
            .get::<_, Option<i32>>(i)
            .map_or(Cell::Null, |v| Cell::Int(i64::from(v))),
        Type::INT2 => row
            .get::<_, Option<i16>>(i)
            .map_or(Cell::Null, |v| Cell::Int(i64::from(v))),
        Type::NUMERIC => row
            .get::<_, Option<rust_decimal::Decimal>>(i)
            .map_or(Cell::Null, Cell::Decimal),
        Type::FLOAT8 => row.get::<_, Option<f64>>(i).map_or(Cell::Null, Cell::Real),
        Type::FLOAT4 => row
            .get::<_, Option<f32>>(i)
            .map_or(Cell::Null, |v| Cell::Real(f64::from(v))),
        Type::BOOL => row.get::<_, Option<bool>>(i).map_or(Cell::Null, Cell::Bool),
        _ => row
            .get::<_, Option<String>>(i)
            .map_or(Cell::Null, Cell::Text),
    }
}

fn read_checksum(client: &mut Client) -> IndexMap<String, String> {
    let mut out = IndexMap::new();
    let rows = client
        .query("SELECT file_name, checksum FROM sprout_checksum", &[])
        .expect("query sprout_checksum");
    for row in rows {
        let name: String = row.get(0);
        let checksum: String = row.get(1);
        out.insert(name, checksum);
    }
    out
}

fn read_history(client: &mut Client) -> Vec<String> {
    let rows = client
        .query(
            "SELECT file_name, table_name, record_key, action FROM sprout_history",
            &[],
        )
        .expect("query sprout_history");
    rows.iter()
        .map(|row| {
            history_row(
                &row.get::<_, String>(0),
                &row.get::<_, String>(1),
                &row.get::<_, String>(2),
                &row.get::<_, String>(3),
            )
        })
        .collect()
}

fn snapshot_all(client: &mut Client, expected: Option<&Yaml>) -> Vec<String> {
    let mut out = Vec::new();
    if let Some(tables) = expected.and_then(Yaml::as_mapping) {
        for (table_name, _) in tables {
            let table = table_name.as_str().expect("table name");
            out.extend(snapshot_rows(table, &read_table(client, table)));
        }
    }
    out.sort();
    out
}

fn assert_sprout_tables_exist(client: &mut Client) {
    client
        .query("SELECT 1 FROM sprout_checksum LIMIT 1", &[])
        .expect("sprout_checksum exists");
    client
        .query("SELECT 1 FROM sprout_history LIMIT 1", &[])
        .expect("sprout_history exists");
}

fn apply_preload(client: &mut Client, preload: &Yaml) {
    let dialect = PostgresDialect;
    use sprout::Dialect;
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
            let placeholders = (1..=cols.len())
                .map(|i| dialect.placeholder(i))
                .collect::<Vec<_>>()
                .join(", ");
            let sql = format!(
                "INSERT INTO {} ({col_sql}) VALUES ({placeholders})",
                dialect.quote(&table.to_ascii_lowercase())
            );
            let values: Vec<sprout::Value> = m.values().map(yaml_to_value).collect();
            let mut backend = PostgresBackend::new(client);
            preload_insert(&mut backend, &sql, &values);
        }
    }
}

/// Run a single preload INSERT in its own committed transaction.
fn preload_insert(backend: &mut PostgresBackend, sql: &str, values: &[sprout::Value]) {
    use sprout::{Conn, TxOutcome};
    sprout::Backend::transaction(backend, &mut |conn: &mut dyn Conn| {
        conn.execute(sql, values)?;
        Ok((TxOutcome::Commit, ()))
    })
    .expect("preload insert");
}
