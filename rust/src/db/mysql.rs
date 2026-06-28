//! The MySQL backend over the synchronous `mysql` crate.
//!
//! Engine [`Value`]s bind as positional `mysql::Value` params; driver rows read
//! back into the internal [`Value`]. The connector returns `DECIMAL` columns as
//! text bytes, so a numeric-looking byte string reads as an exact
//! [`rust_decimal::Decimal`] (case 13); `BIGINT`/`INT` as `Int`.

use super::{Backend, Conn, Row, TxFn, TxOutcome};
use crate::error::{Error, Result};
use crate::value::Value;
use indexmap::IndexMap;
use mysql::consts::ColumnType;
use mysql::prelude::Queryable;
use mysql::{Params, TxOpts, Value as MyValue};
use rust_decimal::Decimal;
use std::str::FromStr;

/// A MySQL backend over the caller's `mysql::Conn`.
pub struct MysqlBackend<'a> {
    conn: &'a mut mysql::Conn,
}

impl<'a> MysqlBackend<'a> {
    /// Wrap the caller's connection. The caller owns its lifecycle.
    pub fn new(conn: &'a mut mysql::Conn) -> Self {
        Self { conn }
    }
}

impl Backend for MysqlBackend<'_> {
    fn transaction<T>(&mut self, f: &mut TxFn<'_, T>) -> Result<T> {
        let tx = self
            .conn
            .start_transaction(TxOpts::default())
            .map_err(db_err)?;
        let mut conn = MyConn { tx };
        match f(&mut conn) {
            Ok((TxOutcome::Commit, v)) => {
                conn.tx.commit().map_err(db_err)?;
                Ok(v)
            }
            Ok((TxOutcome::Rollback, v)) => {
                conn.tx.rollback().map_err(db_err)?;
                Ok(v)
            }
            Err(e) => {
                conn.tx.rollback().map_err(db_err)?;
                Err(e)
            }
        }
    }
}

struct MyConn<'c> {
    tx: mysql::Transaction<'c>,
}

impl Conn for MyConn<'_> {
    fn execute(&mut self, sql: &str, params: &[Value]) -> Result<u64> {
        let mut result = self.tx.exec_iter(sql, to_params(params)).map_err(db_err)?;
        // Drain so the affected-row count is final and the statement completes.
        let affected = result.affected_rows();
        for row in result.by_ref() {
            row.map_err(db_err)?;
        }
        Ok(affected)
    }

    fn query_opt(&mut self, sql: &str, params: &[Value]) -> Result<Option<Row>> {
        let mut result = self.tx.exec_iter(sql, to_params(params)).map_err(db_err)?;
        match result.next() {
            None => Ok(None),
            Some(row) => {
                let row = row.map_err(db_err)?;
                let mut map = IndexMap::new();
                let columns = row.columns_ref();
                for (i, col) in columns.iter().enumerate() {
                    let name = col.name_str().to_ascii_lowercase();
                    let v = row
                        .as_ref(i)
                        .map_or(Value::Null, |raw| my_value(raw, col.column_type()));
                    map.insert(name, v);
                }
                // Drain remaining rows so the result set is consumed.
                for rest in result.by_ref() {
                    rest.map_err(db_err)?;
                }
                Ok(Some(map))
            }
        }
    }
}

/// Engine [`Value`]s -> positional `mysql` params. A decimal binds as its exact
/// text form (the connector round-trips DECIMAL as text); `FkRef` is unreachable
/// (resolved away §8) and binds NULL.
fn to_params(values: &[Value]) -> Params {
    let mapped: Vec<MyValue> = values
        .iter()
        .map(|v| match v {
            Value::Null => MyValue::NULL,
            Value::Bool(b) => MyValue::Int(i64::from(*b)),
            Value::Int(i) => MyValue::Int(*i),
            Value::Float(f) => MyValue::Double(*f),
            Value::Decimal(d) => MyValue::Bytes(d.to_string().into_bytes()),
            Value::Str(s) => MyValue::Bytes(s.clone().into_bytes()),
            Value::FkRef(_) => MyValue::NULL,
        })
        .collect();
    if mapped.is_empty() {
        Params::Empty
    } else {
        Params::Positional(mapped)
    }
}

/// Normalize a driver `mysql::Value` into the internal [`Value`] (§6 read
/// boundary), dispatching on the column's declared type. DECIMAL columns arrive as
/// text `Bytes` and read as an exact decimal so case 13's value-equality holds;
/// all other text (`VARCHAR`, the canonical-JSON `record_key`, the hex `checksum`)
/// stays a `Str` — never coerced to a number even if it looks numeric.
fn my_value(v: &MyValue, col_type: ColumnType) -> Value {
    match v {
        MyValue::NULL => Value::Null,
        MyValue::Int(i) => Value::Int(*i),
        MyValue::UInt(u) => {
            i64::try_from(*u).map_or_else(|_| Value::Str(u.to_string()), Value::Int)
        }
        MyValue::Float(f) => Value::Float(f64::from(*f)),
        MyValue::Double(f) => Value::Float(*f),
        MyValue::Bytes(bytes) => {
            let s = String::from_utf8_lossy(bytes).into_owned();
            let is_decimal = matches!(
                col_type,
                ColumnType::MYSQL_TYPE_DECIMAL | ColumnType::MYSQL_TYPE_NEWDECIMAL
            );
            match (is_decimal, Decimal::from_str(&s)) {
                (true, Ok(d)) => Value::Decimal(d),
                _ => Value::Str(s),
            }
        }
        // Date/Time never appear in the conformance target columns; keep a lossless
        // string form rather than panic on an unexpected type.
        other => Value::Str(format!("{other:?}")),
    }
}

fn db_err(e: mysql::Error) -> Error {
    Error::Database(e.to_string())
}
