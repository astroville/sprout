// Shared comparator + corpus plumbing for the live Postgres and MySQL conformance
// harnesses. The four-surface diff rules are the SQLite runner's, lifted to operate
// on a backend-neutral `Cell` model so each live backend supplies normalized rows
// and reuses one comparator (the `RUNNER.md` anti-drift requirement).
//
// This file is `include!`d by `conformance_postgres.rs` and `conformance_mysql.rs`
// (not a `mod`); each harness brings `IndexMap` and `Yaml` into scope, so they are
// not re-imported here.

use rust_decimal::Decimal;
use std::path::{Path, PathBuf};
use std::str::FromStr;

/// The five conformance target tables, plus the engine-owned metadata tables.
/// Per-case reset drops these (in FK-safe order) and reloads the schema variant.
pub const TARGET_TABLES: &[&str] = &["product", "category", "account", "membership", "order"];
pub const META_TABLES: &[&str] = &["sprout_checksum", "sprout_history"];

pub fn corpus_root() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .parent()
        .expect("crate has a parent dir")
        .join("conformance")
}

pub fn all_case_names() -> Vec<String> {
    let cases_root = corpus_root().join("cases");
    assert!(
        cases_root.is_dir(),
        "conformance corpus not found at {} — failing loudly rather than reporting 0 cases all-green",
        cases_root.display()
    );
    let mut names: Vec<String> = std::fs::read_dir(&cases_root)
        .unwrap_or_else(|e| panic!("read {}: {e}", cases_root.display()))
        .filter_map(|e| e.ok())
        .filter(|e| e.path().is_dir())
        .map(|e| e.file_name().to_string_lossy().into_owned())
        .collect();
    names.sort();
    assert!(!names.is_empty(), "corpus has no cases");
    names
}

pub fn parse_yaml_file(path: &Path) -> Yaml {
    let bytes = std::fs::read(path).unwrap_or_else(|e| panic!("read {}: {e}", path.display()));
    serde_norway::from_slice(&bytes).unwrap_or_else(|e| panic!("parse {}: {e}", path.display()))
}

pub fn read_manifest(path: &Path) -> Vec<String> {
    let text = std::fs::read_to_string(path).expect("read seeds.list");
    text.lines()
        .map(str::trim)
        .filter(|l| !l.is_empty() && !l.starts_with('#'))
        .map(str::to_string)
        .collect()
}

/// Split a multi-statement SQL string into executable statements. `--` line
/// comments are stripped to end-of-line first (the schema variants have header
/// and inline comments but no `--` inside any string literal or identifier), then
/// the comment-free text is split on `;`.
pub fn split_statements(sql: &str) -> Vec<String> {
    let stripped: String = sql
        .lines()
        .map(|line| match line.find("--") {
            Some(idx) => &line[..idx],
            None => line,
        })
        .collect::<Vec<_>>()
        .join("\n");
    stripped
        .split(';')
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .collect()
}

// ---- backend-neutral cell model ----

/// A normalized DB cell from any live backend.
#[derive(Debug, Clone)]
pub enum Cell {
    Null,
    Int(i64),
    Real(f64),
    Decimal(Decimal),
    Text(String),
    Bool(bool),
}

impl Cell {
    pub fn as_decimal(&self) -> Option<Decimal> {
        match self {
            Cell::Int(i) => Some(Decimal::from(*i)),
            Cell::Real(f) => Decimal::from_str(&f.to_string()).ok(),
            Cell::Decimal(d) => Some(*d),
            Cell::Text(s) => Decimal::from_str(s.trim()).ok(),
            Cell::Bool(b) => Some(Decimal::from(i64::from(*b))),
            Cell::Null => None,
        }
    }

    pub fn as_string(&self) -> Option<String> {
        match self {
            Cell::Null => None,
            Cell::Int(i) => Some(i.to_string()),
            Cell::Real(f) => Some(f.to_string()),
            Cell::Decimal(d) => Some(d.to_string()),
            Cell::Text(s) => Some(s.clone()),
            Cell::Bool(b) => Some(b.to_string()),
        }
    }

    pub fn sort_key(&self) -> String {
        match self {
            Cell::Null => " ".to_string(),
            Cell::Int(i) => format!("N{}", Decimal::from(*i).normalize()),
            Cell::Real(f) => Decimal::from_str(&f.to_string())
                .map(|d| format!("N{}", d.normalize()))
                .unwrap_or_else(|_| format!("R{f}")),
            Cell::Decimal(d) => format!("N{}", d.normalize()),
            Cell::Bool(b) => format!("B{b}"),
            Cell::Text(s) => match Decimal::from_str(s) {
                Ok(d) => format!("N{}", d.normalize()),
                Err(_) => format!("S{s}"),
            },
        }
    }

    /// A snapshot string for the idempotency comparison (numeric by value).
    pub fn snapshot(&self) -> String {
        match self {
            Cell::Null => " NULL".to_string(),
            _ => self
                .as_decimal()
                .map(|d| d.normalize().to_string())
                .unwrap_or_else(|| self.as_string().unwrap_or_default()),
        }
    }
}

pub type DbRow = IndexMap<String, Cell>;

// ---- expected-cell model ----

#[derive(Debug, Clone)]
pub enum CellExpect {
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
        matches!(self, CellExpect::Auto | CellExpect::Present | CellExpect::Absent)
    }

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

pub fn yaml_str(v: Option<&Yaml>) -> String {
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

// ---- the four surfaces ----

/// Surface 1: outcomes — exact ordered sequence (engine-side, backend-neutral).
pub fn assert_outcomes(report: &sprout::ApplyReport, expected: Option<&Yaml>) {
    let expected = expected.and_then(Yaml::as_sequence).cloned().unwrap_or_default();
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
                .map(yaml_map_to_pairs)
                .unwrap_or_default();
            format!(
                "{}|{}|{}|{}",
                yaml_str(m.get(Yaml::from("file"))),
                yaml_str(m.get(Yaml::from("table"))),
                key,
                yaml_str(m.get(Yaml::from("outcome")))
            )
        })
        .collect();
    assert_eq!(actual, expected_norm, "surface=outcomes (exact ordered sequence)");
}

fn canonical_key(key: &IndexMap<String, sprout::Value>) -> String {
    key.iter()
        .map(|(k, v)| format!("{}={}", k.to_ascii_lowercase(), value_display(v)))
        .collect::<Vec<_>>()
        .join(",")
}

fn value_display(v: &sprout::Value) -> String {
    match v {
        sprout::Value::Null => "null".to_string(),
        sprout::Value::Bool(b) => b.to_string(),
        sprout::Value::Int(i) => i.to_string(),
        sprout::Value::Float(f) => f.to_string(),
        sprout::Value::Decimal(d) => d.to_string(),
        sprout::Value::Str(s) => s.clone(),
        sprout::Value::FkRef(_) => "<fkref>".to_string(),
    }
}

fn yaml_map_to_pairs(v: &Yaml) -> String {
    let mut out: Vec<String> = Vec::new();
    if let Some(m) = v.as_mapping() {
        for (k, val) in m {
            out.push(format!(
                "{}={}",
                k.as_str().expect("key column").to_ascii_lowercase(),
                yaml_str(Some(val))
            ));
        }
    }
    out.join(",")
}

/// Surface 2: tables — order-independent row matching with the §4 rules.
pub fn assert_tables<F>(expected: Option<&Yaml>, mut read_table: F)
where
    F: FnMut(&str) -> Vec<DbRow>,
{
    let Some(tables) = expected.and_then(Yaml::as_mapping) else {
        return;
    };
    for (table_name, rows) in tables {
        let table = table_name.as_str().expect("table name").to_string();
        let expected_rows: Vec<IndexMap<String, CellExpect>> = rows
            .as_sequence()
            .cloned()
            .unwrap_or_default()
            .iter()
            .map(yaml_row_to_expect)
            .collect();
        let db_rows = read_table(&table);
        match_rows(&format!("table={table}"), &expected_rows, &db_rows);
    }
}

fn match_rows(surface: &str, expected: &[IndexMap<String, CellExpect>], db: &[DbRow]) {
    assert_eq!(
        expected.len(),
        db.len(),
        "{surface} — expected {} rows, got {}",
        expected.len(),
        db.len()
    );
    let mut sort_cols: Vec<String> = Vec::new();
    for row in expected {
        for (k, v) in row {
            if !v.is_sentinel() && !sort_cols.contains(k) {
                sort_cols.push(k.clone());
            }
        }
    }
    let mut exp_sorted: Vec<&IndexMap<String, CellExpect>> = expected.iter().collect();
    let mut db_sorted: Vec<&DbRow> = db.iter().collect();
    exp_sorted.sort_by(|a, b| cmp_by(&sort_cols, a, b, CellExpect::sort_key));
    db_sorted.sort_by(|a, b| cmp_by(&sort_cols, a, b, Cell::sort_key));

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

fn cmp_by<K: Fn(&V) -> String, V>(
    cols: &[String],
    a: &IndexMap<String, V>,
    b: &IndexMap<String, V>,
    key: K,
) -> std::cmp::Ordering {
    for col in cols {
        let ka = a.get(col).map(&key).unwrap_or_default();
        let kb = b.get(col).map(&key).unwrap_or_default();
        match ka.cmp(&kb) {
            std::cmp::Ordering::Equal => continue,
            other => return other,
        }
    }
    std::cmp::Ordering::Equal
}

fn cell_matches(
    expect: &CellExpect,
    actual: Option<&Cell>,
    col: &str,
    db_rows: &[&DbRow],
) -> bool {
    match expect {
        CellExpect::Auto => {
            matches!(actual, Some(c) if !matches!(c, Cell::Null)) && auto_distinct(col, db_rows)
        }
        CellExpect::Null => matches!(actual, Some(Cell::Null) | None),
        CellExpect::Present | CellExpect::Absent => true,
        CellExpect::Num(d) => actual.and_then(Cell::as_decimal).is_some_and(|a| a == *d),
        CellExpect::Str(s) => {
            if let Ok(d) = Decimal::from_str(s) {
                if let Some(actual) = actual {
                    if let Some(a) = actual.as_decimal() {
                        return a == d;
                    }
                }
            }
            actual.and_then(Cell::as_string).as_deref() == Some(s.as_str())
        }
        CellExpect::Bool(b) => actual.and_then(Cell::as_decimal) == Some(Decimal::from(i64::from(*b))),
    }
}

fn auto_distinct(col: &str, db_rows: &[&DbRow]) -> bool {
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

/// Surface 3: checksum — `$present` / `$absent` / exact.
pub fn assert_checksum(expected: Option<&Yaml>, rows: &IndexMap<String, String>) {
    let Some(expected) = expected.and_then(Yaml::as_sequence) else {
        return;
    };
    for e in expected {
        let m = e.as_mapping().expect("checksum row mapping");
        let file_name = yaml_str(m.get(Yaml::from("file_name")));
        let expected_checksum = yaml_str(m.get(Yaml::from("checksum")));
        match expected_checksum.as_str() {
            "$absent" => assert!(
                !rows.contains_key(&file_name),
                "checksum surface — $absent for {file_name}, but a row exists"
            ),
            "$present" => {
                let v = rows
                    .get(&file_name)
                    .unwrap_or_else(|| panic!("checksum surface — $present for {file_name}, no row"));
                assert!(
                    v.len() == 32 && v.chars().all(|c| c.is_ascii_hexdigit() && !c.is_uppercase()),
                    "checksum surface — 32-char lowercase hex for {file_name}, got {v}"
                );
            }
            exact => assert_eq!(
                rows.get(&file_name).map(String::as_str),
                Some(exact),
                "checksum surface — exact digest for {file_name}"
            ),
        }
    }
}

/// Surface 4: history — order-independent, canonical-JSON `record_key`.
pub fn assert_history(expected: Option<&Yaml>, mut actual_rows: Vec<String>) {
    let expected = expected.and_then(Yaml::as_sequence).cloned().unwrap_or_default();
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
    expected_rows.sort();
    actual_rows.sort();
    assert_eq!(actual_rows, expected_rows, "surface=history (order-independent)");
}

/// Build the history-row strings from `(file_name, table_name, record_key, action)`.
pub fn history_row(file_name: &str, table_name: &str, record_key: &str, action: &str) -> String {
    format!("{file_name}|{table_name}|{record_key}|{action}")
}

/// The second-apply mode for a case (`checksum` default or `entries`).
pub fn second_apply_mode(expected: &serde_norway::Mapping) -> String {
    expected
        .get(Yaml::from("second_apply"))
        .and_then(|v| v.as_str())
        .unwrap_or("checksum")
        .to_string()
}

/// Snapshot a set of rows for the idempotency comparison (id excluded, sorted).
pub fn snapshot_rows(table: &str, rows: &[DbRow]) -> Vec<String> {
    let mut out = Vec::new();
    for row in rows {
        let mut parts: Vec<String> = row
            .iter()
            .filter(|(k, _)| *k != "id")
            .map(|(k, v)| format!("{k}={}", v.snapshot()))
            .collect();
        parts.sort();
        out.push(format!("{table}:{}", parts.join(",")));
    }
    out.sort();
    out
}

/// Read a preload value as a `sprout::Value` for direct-SQL preload INSERTs.
pub fn yaml_to_value(v: &Yaml) -> sprout::Value {
    match v {
        Yaml::Null => sprout::Value::Null,
        Yaml::Bool(b) => sprout::Value::Bool(*b),
        Yaml::Number(n) => {
            if let Some(i) = n.as_i64() {
                sprout::Value::Int(i)
            } else {
                sprout::Value::Float(n.as_f64().unwrap_or(0.0))
            }
        }
        Yaml::String(s) => {
            // A scale-preserving quoted decimal string preloads as an exact decimal.
            if let Ok(d) = Decimal::from_str(s) {
                sprout::Value::Decimal(d)
            } else {
                sprout::Value::Str(s.clone())
            }
        }
        other => sprout::Value::Str(yaml_str(Some(other))),
    }
}
