//! The executor: the three actions, five outcomes, FK resolution, change
//! detection, partial-update, and the per-file transaction + rollback model.
//!
//! The executor is written once against the narrow [`Backend`] / [`Conn`] surface
//! (`crate::db`) and the [`Dialect`] seam, so the same apply semantics drive
//! SQLite, Postgres, and MySQL. The backend moves bytes and owns the transaction
//! boundary; the dialect spells the per-engine SQL (`$N` vs `?`, quote char,
//! metadata DDL). Nothing here names a concrete driver type.

use crate::db::{Backend, Conn, Row, TxOutcome};
use crate::dialect::Dialect;
use crate::error::Error;
use crate::error::Result;
use crate::loader::{Action, SeedEntry, SeedFile};
use crate::record_key::to_canonical_json;
use crate::value::{values_equal, Value};
use crate::{ApplyReport, EntryResult, FileResult, Outcome};
use indexmap::IndexMap;
use std::sync::Arc;

/// Drives a set of ordered seed files against a [`Backend`].
pub struct Executor<'a, B: Backend> {
    backend: &'a mut B,
    dialect: Arc<dyn Dialect>,
    record_history: bool,
}

impl<'a, B: Backend> Executor<'a, B> {
    /// A new executor on the caller's backend.
    pub fn new(backend: &'a mut B, dialect: Arc<dyn Dialect>, record_history: bool) -> Self {
        Self {
            backend,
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
        let ddl = self.dialect.metadata_ddl();
        self.backend.transaction(&mut |conn| {
            for stmt in &ddl {
                conn.execute(stmt, &[])?;
            }
            Ok((TxOutcome::Commit, ()))
        })
    }

    fn is_already_applied(&mut self, file: &SeedFile) -> Result<bool> {
        let dialect = self.dialect.as_ref();
        let sql = format!(
            "SELECT {} FROM sprout_checksum WHERE {} = {}",
            dialect.quote("checksum"),
            dialect.quote("file_name"),
            dialect.placeholder(1)
        );
        let name = Value::Str(file.name.clone());
        let want = file.checksum.clone();
        self.backend.transaction(&mut |conn| {
            let row = conn.query_opt(&sql, std::slice::from_ref(&name))?;
            let stored = row.and_then(|r| match r.get("checksum") {
                Some(Value::Str(s)) => Some(s.clone()),
                _ => None,
            });
            Ok((TxOutcome::Commit, stored.as_deref() == Some(want.as_str())))
        })
    }

    /// Execute one seed file as a single transaction (`format.md` §10).
    fn execute_file(&mut self, file: &SeedFile) -> Result<FileResult> {
        let dialect = Arc::clone(&self.dialect);
        let record_history = self.record_history;
        self.backend.transaction(&mut |conn| {
            let ctx = EntryCtx {
                dialect: dialect.as_ref(),
                record_history,
            };
            let mut results = Vec::new();
            for entry in &file.entries {
                let result = ctx.execute_entry(conn, entry);
                let outcome = result.outcome;

                if outcome == Outcome::Failed {
                    // First FAILED -> roll back the whole file, stop processing,
                    // do NOT update the checksum (so the file re-runs).
                    results.push(result);
                    return Ok((
                        TxOutcome::Rollback,
                        FileResult {
                            name: file.name.clone(),
                            success: false,
                            entries: results,
                        },
                    ));
                }

                if ctx.record_history && outcome != Outcome::Skipped {
                    ctx.write_history(conn, &file.name, &result)?;
                }
                results.push(result);
            }

            ctx.update_checksum(conn, &file.name, &file.checksum)?;
            Ok((
                TxOutcome::Commit,
                FileResult {
                    name: file.name.clone(),
                    success: true,
                    entries: results,
                },
            ))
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
    fn execute_entry(&self, conn: &mut dyn Conn, entry: &SeedEntry) -> EntryResult {
        let outcome = match entry.action {
            Action::Upsert => self.execute_upsert(conn, entry),
            Action::Create => self.execute_create(conn, entry),
            Action::Delete => self.execute_delete(conn, entry),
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
        conn: &mut dyn Conn,
        entry: &SeedEntry,
    ) -> Result<(Outcome, IndexMap<String, Value>)> {
        let identity = self.lookup_values(entry)?;
        let resolved = self.resolve_references(conn, &entry.data)?;
        let existing = self.find_record(conn, &entry.table, &identity)?;

        match existing {
            Some(existing) => {
                let changes = detect_changes(&existing, &resolved);
                if changes.is_empty() {
                    Ok((Outcome::Skipped, identity))
                } else {
                    self.update_record(conn, &entry.table, &identity, &changes)?;
                    Ok((Outcome::Updated, identity))
                }
            }
            None => {
                self.insert_record(conn, &entry.table, &resolved)?;
                Ok((Outcome::Inserted, identity))
            }
        }
    }

    fn execute_create(
        &self,
        conn: &mut dyn Conn,
        entry: &SeedEntry,
    ) -> Result<(Outcome, IndexMap<String, Value>)> {
        let identity = self.lookup_values(entry)?;
        // CREATE checks existence BEFORE resolving FK directives (§5.2).
        if self.find_record(conn, &entry.table, &identity)?.is_some() {
            return Ok((Outcome::Skipped, identity));
        }
        let resolved = self.resolve_references(conn, &entry.data)?;
        self.insert_record(conn, &entry.table, &resolved)?;
        Ok((Outcome::Inserted, identity))
    }

    fn execute_delete(
        &self,
        conn: &mut dyn Conn,
        entry: &SeedEntry,
    ) -> Result<(Outcome, IndexMap<String, Value>)> {
        let match_ = self.match_values(entry);
        if match_.is_empty() {
            // Empty/absent match -> SKIPPED; never delete-all (§5.2).
            return Ok((Outcome::Skipped, match_));
        }
        if self.find_record(conn, &entry.table, &match_)?.is_none() {
            return Ok((Outcome::Skipped, match_));
        }
        self.delete_record(conn, &entry.table, &match_)?;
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
        conn: &mut dyn Conn,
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
                    let referenced = self.find_record(conn, field, &lookup)?.ok_or_else(|| {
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
    /// (lowercased column names) [`Row`], or `None`.
    fn find_record(
        &self,
        conn: &mut dyn Conn,
        table: &str,
        where_: &IndexMap<String, Value>,
    ) -> Result<Option<Row>> {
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
        let params: Vec<Value> = where_.values().cloned().collect();
        conn.query_opt(&sql, &params)
    }

    fn insert_record(
        &self,
        conn: &mut dyn Conn,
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
        let params: Vec<Value> = data.values().cloned().collect();
        conn.execute(&sql, &params)?;
        Ok(())
    }

    fn update_record(
        &self,
        conn: &mut dyn Conn,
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
        let mut params: Vec<Value> = changes.values().cloned().collect();
        params.extend(where_.values().cloned());
        conn.execute(&sql, &params)?;
        Ok(())
    }

    fn delete_record(
        &self,
        conn: &mut dyn Conn,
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
        let params: Vec<Value> = where_.values().cloned().collect();
        conn.execute(&sql, &params)?;
        Ok(())
    }

    // ---- metadata writes ----

    fn write_history(
        &self,
        conn: &mut dyn Conn,
        file_name: &str,
        result: &EntryResult,
    ) -> Result<()> {
        let record_key = to_canonical_json(&result.key);
        let action = result.outcome.as_lowercase();
        let d = self.dialect;
        let sql = format!(
            "INSERT INTO sprout_history ({}, {}, {}, {}) VALUES ({}, {}, {}, {})",
            d.quote("file_name"),
            d.quote("table_name"),
            d.quote("record_key"),
            d.quote("action"),
            d.placeholder(1),
            d.placeholder(2),
            d.placeholder(3),
            d.placeholder(4),
        );
        let params = [
            Value::Str(file_name.to_string()),
            Value::Str(result.table.clone()),
            Value::Str(record_key),
            Value::Str(action.to_string()),
        ];
        conn.execute(&sql, &params)?;
        Ok(())
    }

    fn update_checksum(&self, conn: &mut dyn Conn, file_name: &str, checksum: &str) -> Result<()> {
        let d = self.dialect;
        let exists_sql = format!(
            "SELECT {} FROM sprout_checksum WHERE {} = {}",
            d.quote("file_name"),
            d.quote("file_name"),
            d.placeholder(1)
        );
        let exists = conn
            .query_opt(&exists_sql, &[Value::Str(file_name.to_string())])?
            .is_some();
        if exists {
            let sql = format!(
                "UPDATE sprout_checksum SET {} = {} WHERE {} = {}",
                d.quote("checksum"),
                d.placeholder(1),
                d.quote("file_name"),
                d.placeholder(2)
            );
            conn.execute(
                &sql,
                &[
                    Value::Str(checksum.to_string()),
                    Value::Str(file_name.to_string()),
                ],
            )?;
        } else {
            let sql = format!(
                "INSERT INTO sprout_checksum ({}, {}) VALUES ({}, {})",
                d.quote("file_name"),
                d.quote("checksum"),
                d.placeholder(1),
                d.placeholder(2)
            );
            conn.execute(
                &sql,
                &[
                    Value::Str(file_name.to_string()),
                    Value::Str(checksum.to_string()),
                ],
            )?;
        }
        Ok(())
    }
}

/// Change detection: return only fields whose new value differs by value (§6).
fn detect_changes(existing: &Row, resolved: &IndexMap<String, Value>) -> IndexMap<String, Value> {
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
