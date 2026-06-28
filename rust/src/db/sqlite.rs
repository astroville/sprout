//! The `rusqlite` (SQLite) backend. This is the Tier-1 reference backend; its
//! emitted behavior is fixed by the SQLite conformance gate and MUST stay
//! unchanged as Postgres/MySQL are added beside it.

use super::{Backend, Conn, Row, TxFn, TxOutcome};
use crate::error::{Error, Result};
use crate::value::Value;
use indexmap::IndexMap;
use rusqlite::types::{ToSql, ToSqlOutput, Value as SqlValue, ValueRef};

/// A SQLite backend over the caller's `rusqlite` connection.
pub struct SqliteBackend<'a> {
    conn: &'a mut rusqlite::Connection,
}

impl<'a> SqliteBackend<'a> {
    /// Wrap the caller's connection. The caller owns its lifecycle.
    pub fn new(conn: &'a mut rusqlite::Connection) -> Self {
        Self { conn }
    }
}

impl Backend for SqliteBackend<'_> {
    fn transaction<T>(&mut self, f: &mut TxFn<'_, T>) -> Result<T> {
        let tx = self.conn.transaction().map_err(db_err)?;
        // Run the unit of work in an inner scope so the `SqliteConn` borrow of `tx`
        // ends before `tx.commit()` / `tx.rollback()` consumes it.
        let outcome = {
            let mut conn = SqliteConn { tx: &tx };
            f(&mut conn)
        };
        match outcome {
            Ok((TxOutcome::Commit, v)) => {
                tx.commit().map_err(db_err)?;
                Ok(v)
            }
            Ok((TxOutcome::Rollback, v)) => {
                tx.rollback().map_err(db_err)?;
                Ok(v)
            }
            Err(e) => {
                tx.rollback().map_err(db_err)?;
                Err(e)
            }
        }
    }
}

struct SqliteConn<'t> {
    tx: &'t rusqlite::Transaction<'t>,
}

impl Conn for SqliteConn<'_> {
    fn execute(&mut self, sql: &str, params: &[Value]) -> Result<u64> {
        let binds = bind_params(params);
        let n = self
            .tx
            .execute(sql, rusqlite::params_from_iter(binds.iter()))
            .map_err(db_err)?;
        Ok(n as u64)
    }

    fn query_opt(&mut self, sql: &str, params: &[Value]) -> Result<Option<Row>> {
        let mut stmt = self.tx.prepare(sql).map_err(db_err)?;
        let column_names: Vec<String> = stmt
            .column_names()
            .into_iter()
            .map(|c| c.to_ascii_lowercase())
            .collect();
        let binds = bind_params(params);
        let mut rows = stmt
            .query(rusqlite::params_from_iter(binds.iter()))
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

fn bind_params(values: &[Value]) -> Vec<Bind<'_>> {
    values.iter().map(Bind).collect()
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
