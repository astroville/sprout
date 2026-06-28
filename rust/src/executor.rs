//! The executor: the three actions, five outcomes, FK resolution, change
//! detection, partial-update, and the per-file transaction + rollback model.
//!
//! Backed by `rusqlite` for the Tier-1 SQLite conformance gate. The DB-touching
//! surface is deliberately small (find / insert / update / delete / read-existing
//! / metadata writes) so a future async (`sqlx`) backend can replace it behind
//! the same engine logic and the same [`Dialect`] seam.

use crate::dialect::Dialect;
use crate::error::{Error, Result};
use crate::loader::{Action, SeedEntry, SeedFile};
use crate::record_key::to_canonical_json;
use crate::value::{values_equal, Value};
use crate::{ApplyReport, EntryResult, FileResult, Outcome};
use indexmap::IndexMap;
use rusqlite::types::{ToSql, ToSqlOutput, Value as SqlValue, ValueRef};
use rusqlite::{Connection, Transaction};
use std::sync::Arc;

/// Drives a set of ordered seed files against a `rusqlite` connection.
pub struct Executor<'a> {
    conn: &'a mut Connection,
    dialect: Arc<dyn Dialect>,
    record_history: bool,
}

impl<'a> Executor<'a> {
    /// A new executor on the caller's connection.
    pub fn new(conn: &'a mut Connection, dialect: Arc<dyn Dialect>, record_history: bool) -> Self {
        Self {
            conn,
            dialect,
            record_history,
        }
    }

    /// Ensure the metadata tables exist (idempotent), then apply every file:
    /// checksum-skip unchanged files, run the rest each in its own transaction.
    pub fn apply(&mut self, files: &[SeedFile]) -> Result<ApplyReport> {
        self.ensure_metadata_tables()?;
        let mut report = ApplyReport { files: Vec::new() };
        for file in files {
            if self.is_already_applied(file)? {
                continue;
            }
            report.files.push(self.execute_file(file)?);
        }
        Ok(report)
    }

    /// Force-apply every file, bypassing the checksum file-skip (`force` path).
    /// Used by `second_apply: entries` cases to test entry-level idempotency.
    pub fn force_apply(&mut self, files: &[SeedFile]) -> Result<ApplyReport> {
        self.ensure_metadata_tables()?;
        let mut report = ApplyReport { files: Vec::new() };
        for file in files {
            report.files.push(self.execute_file(file)?);
        }
        Ok(report)
    }

    fn ensure_metadata_tables(&mut self) -> Result<()> {
        for ddl in self.dialect.metadata_ddl() {
            self.conn.execute(&ddl, []).map_err(db_err)?;
        }
        Ok(())
    }

    fn is_already_applied(&mut self, file: &SeedFile) -> Result<bool> {
        let stored: Option<String> = self
            .conn
            .query_row(
                "SELECT checksum FROM sprout_checksum WHERE file_name = ?",
                [&file.name],
                |row| row.get(0),
            )
            .ok();
        Ok(stored.as_deref() == Some(file.checksum.as_str()))
    }

    /// Execute one seed file as a single transaction (`format.md` §10).
    fn execute_file(&mut self, file: &SeedFile) -> Result<FileResult> {
        let tx = self.conn.transaction().map_err(db_err)?;
        let ctx = EntryCtx {
            dialect: self.dialect.as_ref(),
            record_history: self.record_history,
        };

        let mut results = Vec::new();
        for entry in &file.entries {
            let result = ctx.execute_entry(&tx, entry);
            let outcome = result.outcome;

            if outcome == Outcome::Failed {
                // First FAILED -> roll back the whole file, stop processing,
                // do NOT update the checksum (so the file re-runs).
                results.push(result);
                tx.rollback().map_err(db_err)?;
                return Ok(FileResult {
                    name: file.name.clone(),
                    success: false,
                    entries: results,
                });
            }

            if ctx.record_history && outcome != Outcome::Skipped {
                ctx.write_history(&tx, &file.name, &result)?;
            }
            results.push(result);
        }

        ctx.update_checksum(&tx, &file.name, &file.checksum)?;
        tx.commit().map_err(db_err)?;
        Ok(FileResult {
            name: file.name.clone(),
            success: true,
            entries: results,
        })
    }
}

/// Per-entry execution context (immutable config threaded through the entry logic).
struct EntryCtx<'d> {
    dialect: &'d dyn Dialect,
    record_history: bool,
}

impl EntryCtx<'_> {
    /// Execute one entry; any error -> [`Outcome::Failed`] (not a propagated Err).
    fn execute_entry(&self, tx: &Transaction<'_>, entry: &SeedEntry) -> EntryResult {
        let outcome = match entry.action {
            Action::Upsert => self.execute_upsert(tx, entry),
            Action::Create => self.execute_create(tx, entry),
            Action::Delete => self.execute_delete(tx, entry),
        };
        match outcome {
            Ok((outcome, key)) => EntryResult {
                table: entry.table.clone(),
                key,
                outcome,
            },
            Err(_) => EntryResult {
                table: entry.table.clone(),
                key: self.identity_for(entry).unwrap_or_default(),
                outcome: Outcome::Failed,
            },
        }
    }

    fn execute_upsert(
        &self,
        tx: &Transaction<'_>,
        entry: &SeedEntry,
    ) -> Result<(Outcome, IndexMap<String, Value>)> {
        let identity = self.lookup_values(entry)?;
        let resolved = self.resolve_references(tx, &entry.data)?;
        let existing = self.find_record(tx, &entry.table, &identity)?;

        match existing {
            Some(existing) => {
                let changes = detect_changes(&existing, &resolved);
                if changes.is_empty() {
                    Ok((Outcome::Skipped, identity))
                } else {
                    self.update_record(tx, &entry.table, &identity, &changes)?;
                    Ok((Outcome::Updated, identity))
                }
            }
            None => {
                self.insert_record(tx, &entry.table, &resolved)?;
                Ok((Outcome::Inserted, identity))
            }
        }
    }

    fn execute_create(
        &self,
        tx: &Transaction<'_>,
        entry: &SeedEntry,
    ) -> Result<(Outcome, IndexMap<String, Value>)> {
        let identity = self.lookup_values(entry)?;
        // CREATE checks existence BEFORE resolving FK directives (§5.2).
        if self.find_record(tx, &entry.table, &identity)?.is_some() {
            return Ok((Outcome::Skipped, identity));
        }
        let resolved = self.resolve_references(tx, &entry.data)?;
        self.insert_record(tx, &entry.table, &resolved)?;
        Ok((Outcome::Inserted, identity))
    }

    fn execute_delete(
        &self,
        tx: &Transaction<'_>,
        entry: &SeedEntry,
    ) -> Result<(Outcome, IndexMap<String, Value>)> {
        let match_ = self.match_values(entry);
        if match_.is_empty() {
            // Empty/absent match -> SKIPPED; never delete-all (§5.2).
            return Ok((Outcome::Skipped, match_));
        }
        if self.find_record(tx, &entry.table, &match_)?.is_none() {
            return Ok((Outcome::Skipped, match_));
        }
        self.delete_record(tx, &entry.table, &match_)?;
        Ok((Outcome::Deleted, match_))
    }

    // ---- identity extraction (case-folded, §7) ----

    /// Identity columns for upsert/create: key fields read from `data`,
    /// lowercased. A missing key field is an error -> entry FAILED.
    fn lookup_values(&self, entry: &SeedEntry) -> Result<IndexMap<String, Value>> {
        let mut out = IndexMap::new();
        for k in &entry.key_fields {
            let v = entry.data.get(k).ok_or_else(|| {
                Error::Database(format!(
                    "key field '{k}' not found in data for table '{}'",
                    entry.table
                ))
            })?;
            out.insert(k.to_ascii_lowercase(), v.clone());
        }
        Ok(out)
    }

    /// Identity columns for delete: the `match` map, lowercased.
    fn match_values(&self, entry: &SeedEntry) -> IndexMap<String, Value> {
        let mut out = IndexMap::new();
        for (k, v) in &entry.match_ {
            out.insert(k.to_ascii_lowercase(), v.clone());
        }
        out
    }

    /// Identity for the FAILED report, best-effort (never itself fails).
    fn identity_for(&self, entry: &SeedEntry) -> Option<IndexMap<String, Value>> {
        match entry.action {
            Action::Delete => Some(self.match_values(entry)),
            _ => self.lookup_values(entry).ok(),
        }
    }

    // ---- FK resolution (§8) ----

    /// Resolve every FK directive in top-level `data` to a synthesized
    /// `<field>_id` scalar; lowercase every resolved key (§7, §8). No recursion.
    fn resolve_references(
        &self,
        tx: &Transaction<'_>,
        data: &IndexMap<String, Value>,
    ) -> Result<IndexMap<String, Value>> {
        let mut resolved = IndexMap::new();
        for (field, value) in data {
            match value {
                Value::FkRef(criteria) => {
                    // All criteria values must be scalar (non-scalar -> hard failure).
                    for cv in criteria.values() {
                        if !cv.is_scalar() {
                            return Err(Error::Database(format!(
                                "non-scalar FK criterion in field '{field}'"
                            )));
                        }
                    }
                    // Lookup criteria keys are also case-folded for the WHERE clause.
                    let mut lookup = IndexMap::new();
                    for (ck, cv) in criteria {
                        lookup.insert(ck.to_ascii_lowercase(), cv.clone());
                    }
                    let referenced = self.find_record(tx, field, &lookup)?.ok_or_else(|| {
                        Error::Database(format!("referenced record not found: {field} {lookup:?}"))
                    })?;
                    let id = referenced.get("id").cloned().unwrap_or(Value::Null);
                    resolved.insert(format!("{}_id", field.to_ascii_lowercase()), id);
                }
                scalar => {
                    resolved.insert(field.to_ascii_lowercase(), scalar.clone());
                }
            }
        }
        Ok(resolved)
    }

    // ---- SQL operations ----

    /// SELECT * by an AND-ed identity map; return the row as a case-folded
    /// (lowercased column names) `Value` map, or `None`.
    fn find_record(
        &self,
        tx: &Transaction<'_>,
        table: &str,
        where_: &IndexMap<String, Value>,
    ) -> Result<Option<IndexMap<String, Value>>> {
        let mut idx = 0;
        let where_clause = where_
            .keys()
            .map(|c| {
                idx += 1;
                format!(
                    "{} = {}",
                    self.dialect.quote(c),
                    self.dialect.placeholder(idx)
                )
            })
            .collect::<Vec<_>>()
            .join(" AND ");
        let sql = format!(
            "SELECT * FROM {} WHERE {}",
            self.dialect.quote(table),
            where_clause
        );

        let mut stmt = tx.prepare(&sql).map_err(db_err)?;
        let column_names: Vec<String> = stmt
            .column_names()
            .into_iter()
            .map(|c| c.to_ascii_lowercase())
            .collect();
        let params = bind_params(where_.values());
        let mut rows = stmt
            .query(rusqlite::params_from_iter(params.iter()))
            .map_err(db_err)?;

        match rows.next().map_err(db_err)? {
            None => Ok(None),
            Some(row) => {
                let mut map = IndexMap::new();
                for (i, name) in column_names.iter().enumerate() {
                    let v = sql_value_to_value(row.get_ref(i).map_err(db_err)?);
                    map.insert(name.clone(), v);
                }
                Ok(Some(map))
            }
        }
    }

    fn insert_record(
        &self,
        tx: &Transaction<'_>,
        table: &str,
        data: &IndexMap<String, Value>,
    ) -> Result<()> {
        let cols = data
            .keys()
            .map(|c| self.dialect.quote(c))
            .collect::<Vec<_>>()
            .join(", ");
        let placeholders = (1..=data.len())
            .map(|i| self.dialect.placeholder(i))
            .collect::<Vec<_>>()
            .join(", ");
        let sql = format!(
            "INSERT INTO {} ({}) VALUES ({})",
            self.dialect.quote(table),
            cols,
            placeholders
        );
        let params = bind_params(data.values());
        tx.execute(&sql, rusqlite::params_from_iter(params.iter()))
            .map_err(db_err)?;
        Ok(())
    }

    fn update_record(
        &self,
        tx: &Transaction<'_>,
        table: &str,
        where_: &IndexMap<String, Value>,
        changes: &IndexMap<String, Value>,
    ) -> Result<()> {
        let mut idx = 0;
        let set_clause = changes
            .keys()
            .map(|c| {
                idx += 1;
                format!(
                    "{} = {}",
                    self.dialect.quote(c),
                    self.dialect.placeholder(idx)
                )
            })
            .collect::<Vec<_>>()
            .join(", ");
        let where_clause = where_
            .keys()
            .map(|c| {
                idx += 1;
                format!(
                    "{} = {}",
                    self.dialect.quote(c),
                    self.dialect.placeholder(idx)
                )
            })
            .collect::<Vec<_>>()
            .join(" AND ");
        let sql = format!(
            "UPDATE {} SET {} WHERE {}",
            self.dialect.quote(table),
            set_clause,
            where_clause
        );
        let mut params = bind_params(changes.values());
        params.extend(bind_params(where_.values()));
        tx.execute(&sql, rusqlite::params_from_iter(params.iter()))
            .map_err(db_err)?;
        Ok(())
    }

    fn delete_record(
        &self,
        tx: &Transaction<'_>,
        table: &str,
        where_: &IndexMap<String, Value>,
    ) -> Result<()> {
        let mut idx = 0;
        let where_clause = where_
            .keys()
            .map(|c| {
                idx += 1;
                format!(
                    "{} = {}",
                    self.dialect.quote(c),
                    self.dialect.placeholder(idx)
                )
            })
            .collect::<Vec<_>>()
            .join(" AND ");
        let sql = format!(
            "DELETE FROM {} WHERE {}",
            self.dialect.quote(table),
            where_clause
        );
        let params = bind_params(where_.values());
        tx.execute(&sql, rusqlite::params_from_iter(params.iter()))
            .map_err(db_err)?;
        Ok(())
    }

    // ---- metadata writes ----

    fn write_history(
        &self,
        tx: &Transaction<'_>,
        file_name: &str,
        result: &EntryResult,
    ) -> Result<()> {
        let record_key = to_canonical_json(&result.key);
        let action = result.outcome.as_lowercase();
        tx.execute(
            "INSERT INTO sprout_history (file_name, table_name, record_key, action) VALUES (?, ?, ?, ?)",
            rusqlite::params![file_name, result.table, record_key, action],
        )
        .map_err(db_err)?;
        Ok(())
    }

    fn update_checksum(&self, tx: &Transaction<'_>, file_name: &str, checksum: &str) -> Result<()> {
        let exists: bool = tx
            .query_row(
                "SELECT 1 FROM sprout_checksum WHERE file_name = ?",
                [file_name],
                |_| Ok(()),
            )
            .is_ok();
        if exists {
            tx.execute(
                "UPDATE sprout_checksum SET checksum = ?, applied_at = CURRENT_TIMESTAMP WHERE file_name = ?",
                rusqlite::params![checksum, file_name],
            )
            .map_err(db_err)?;
        } else {
            tx.execute(
                "INSERT INTO sprout_checksum (file_name, checksum) VALUES (?, ?)",
                rusqlite::params![file_name, checksum],
            )
            .map_err(db_err)?;
        }
        Ok(())
    }
}

/// Change detection: return only fields whose new value differs by value (§6).
fn detect_changes(
    existing: &IndexMap<String, Value>,
    resolved: &IndexMap<String, Value>,
) -> IndexMap<String, Value> {
    let mut changes = IndexMap::new();
    for (field, new_value) in resolved {
        // existing already has lowercased keys; resolved keys are lowercased too.
        let old_value = existing.get(field).unwrap_or(&Value::Null);
        if !values_equal(old_value, new_value) {
            changes.insert(field.clone(), new_value.clone());
        }
    }
    changes
}

/// A bindable wrapper so a [`Value`] can be passed to `rusqlite`.
struct Bind<'v>(&'v Value);

impl ToSql for Bind<'_> {
    fn to_sql(&self) -> rusqlite::Result<ToSqlOutput<'_>> {
        let out = match self.0 {
            Value::Null => ToSqlOutput::Owned(SqlValue::Null),
            Value::Bool(b) => ToSqlOutput::Owned(SqlValue::Integer(i64::from(*b))),
            Value::Int(i) => ToSqlOutput::Owned(SqlValue::Integer(*i)),
            Value::Float(f) => ToSqlOutput::Owned(SqlValue::Real(*f)),
            Value::Decimal(d) => ToSqlOutput::Owned(SqlValue::Text(d.to_string())),
            Value::Str(s) => ToSqlOutput::Owned(SqlValue::Text(s.clone())),
            // Unreachable: FkRef is resolved away before binding (§8). Bind NULL
            // defensively rather than panic across the API boundary.
            Value::FkRef(_) => ToSqlOutput::Owned(SqlValue::Null),
        };
        Ok(out)
    }
}

fn bind_params<'v, I>(values: I) -> Vec<Bind<'v>>
where
    I: IntoIterator<Item = &'v Value>,
{
    values.into_iter().map(Bind).collect()
}

/// Normalize a driver-returned column into the internal [`Value`] (§6 read boundary).
fn sql_value_to_value(v: ValueRef<'_>) -> Value {
    match v {
        ValueRef::Null => Value::Null,
        ValueRef::Integer(i) => Value::Int(i),
        ValueRef::Real(f) => Value::Float(f),
        ValueRef::Text(bytes) => Value::Str(String::from_utf8_lossy(bytes).into_owned()),
        ValueRef::Blob(bytes) => Value::Str(String::from_utf8_lossy(bytes).into_owned()),
    }
}

fn db_err(e: rusqlite::Error) -> Error {
    Error::Database(e.to_string())
}
