//! The Postgres backend over the synchronous `postgres` crate.
//!
//! Dynamic seed values bind through a [`PgBind`] wrapper (a `ToSql` over the
//! engine's [`Value`]); driver rows read back into the internal [`Value`] by
//! inspecting each column's Postgres type, so a `NUMERIC` reads as an exact
//! [`rust_decimal::Decimal`] (case 13) and `BIGINT` as an `Int`.

use super::{Backend, Conn, Row, TxFn, TxOutcome};
use crate::error::{Error, Result};
use crate::value::Value;
use indexmap::IndexMap;
use postgres::types::{to_sql_checked, IsNull, ToSql, Type};
use postgres::Client;
use rust_decimal::Decimal;
use std::error::Error as StdError;

/// A Postgres backend over the caller's `postgres::Client`.
pub struct PostgresBackend<'a> {
    client: &'a mut Client,
}

impl<'a> PostgresBackend<'a> {
    /// Wrap the caller's client. The caller owns its lifecycle.
    pub fn new(client: &'a mut Client) -> Self {
        Self { client }
    }
}

impl Backend for PostgresBackend<'_> {
    fn transaction<T>(&mut self, f: &mut TxFn<'_, T>) -> Result<T> {
        let tx = self.client.transaction().map_err(db_err)?;
        let mut conn = PgConn { tx };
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

struct PgConn<'c> {
    tx: postgres::Transaction<'c>,
}

impl Conn for PgConn<'_> {
    fn execute(&mut self, sql: &str, params: &[Value]) -> Result<u64> {
        let binds: Vec<PgBind> = params.iter().map(PgBind).collect();
        let refs: Vec<&(dyn ToSql + Sync)> =
            binds.iter().map(|b| b as &(dyn ToSql + Sync)).collect();
        self.tx.execute(sql, &refs).map_err(db_err)
    }

    fn query_opt(&mut self, sql: &str, params: &[Value]) -> Result<Option<Row>> {
        let binds: Vec<PgBind> = params.iter().map(PgBind).collect();
        let refs: Vec<&(dyn ToSql + Sync)> =
            binds.iter().map(|b| b as &(dyn ToSql + Sync)).collect();
        let row = self.tx.query_opt(sql, &refs).map_err(db_err)?;
        match row {
            None => Ok(None),
            Some(row) => {
                let mut map = IndexMap::new();
                for (i, col) in row.columns().iter().enumerate() {
                    let name = col.name().to_ascii_lowercase();
                    map.insert(name, pg_value(&row, i, col.type_()));
                }
                Ok(Some(map))
            }
        }
    }
}

/// Read column `i` of a Postgres row into the internal [`Value`], dispatching on
/// the column's Postgres type. NUMERIC reads as an exact decimal; the integer
/// types as `Int`; text/varchar as `Str`; bool as `Bool`; everything else falls
/// back to a string form so an unexpected type never panics.
fn pg_value(row: &postgres::Row, i: usize, ty: &Type) -> Value {
    match *ty {
        Type::INT8 => row.get::<_, Option<i64>>(i).map_or(Value::Null, Value::Int),
        Type::INT4 => row
            .get::<_, Option<i32>>(i)
            .map_or(Value::Null, |v| Value::Int(i64::from(v))),
        Type::INT2 => row
            .get::<_, Option<i16>>(i)
            .map_or(Value::Null, |v| Value::Int(i64::from(v))),
        Type::NUMERIC => row
            .get::<_, Option<Decimal>>(i)
            .map_or(Value::Null, Value::Decimal),
        Type::FLOAT8 => row
            .get::<_, Option<f64>>(i)
            .map_or(Value::Null, Value::Float),
        Type::FLOAT4 => row
            .get::<_, Option<f32>>(i)
            .map_or(Value::Null, |v| Value::Float(f64::from(v))),
        Type::BOOL => row
            .get::<_, Option<bool>>(i)
            .map_or(Value::Null, Value::Bool),
        Type::TEXT | Type::VARCHAR | Type::BPCHAR | Type::NAME | Type::UNKNOWN => row
            .get::<_, Option<String>>(i)
            .map_or(Value::Null, Value::Str),
        _ => row
            .get::<_, Option<String>>(i)
            .map_or(Value::Null, Value::Str),
    }
}

/// A `ToSql` over the engine's [`Value`], binding each scalar to the matching
/// Postgres type. A decimal binds as `NUMERIC` (exact, no float drift); a NULL
/// binds as a typed null; `FkRef` is unreachable (resolved away §8) and binds NULL.
#[derive(Debug)]
struct PgBind<'v>(&'v Value);

impl ToSql for PgBind<'_> {
    fn to_sql(
        &self,
        ty: &Type,
        out: &mut postgres::types::private::BytesMut,
    ) -> std::result::Result<IsNull, Box<dyn StdError + Sync + Send>> {
        // Bind to match the column type Postgres inferred for this parameter.
        // The integer/float/decimal `ToSql` impls each accept only their own OID
        // (`i64` -> INT8, `i32` -> INT4, `f64` -> FLOAT8, …), so a numeric scalar
        // must be down/cross-cast to the inferred type rather than always binding
        // `i64`/`f64`. NULL/strings/bools pass through unchanged.
        if let Some(value) = numeric_for(self.0) {
            match *ty {
                Type::INT8 => return value.as_i64().to_sql(ty, out),
                Type::INT4 => return (value.as_i64() as i32).to_sql(ty, out),
                Type::INT2 => return (value.as_i64() as i16).to_sql(ty, out),
                Type::FLOAT8 => return value.as_f64().to_sql(ty, out),
                Type::FLOAT4 => return (value.as_f64() as f32).to_sql(ty, out),
                Type::NUMERIC => {
                    if let Some(d) = value.as_decimal() {
                        return d.to_sql(ty, out);
                    }
                }
                _ => {}
            }
        }
        match self.0 {
            Value::Null => Ok(IsNull::Yes),
            Value::Bool(b) => b.to_sql(ty, out),
            Value::Int(i) => i.to_sql(ty, out),
            Value::Float(f) => f.to_sql(ty, out),
            Value::Decimal(d) => d.to_sql(ty, out),
            Value::Str(s) => s.to_sql(ty, out),
            Value::FkRef(_) => Ok(IsNull::Yes),
        }
    }

    fn accepts(_ty: &Type) -> bool {
        // The engine only targets the column types in the conformance schema;
        // accept any so a dynamic bind is never rejected pre-flight.
        true
    }

    to_sql_checked!();
}

/// A numeric scalar normalized for cross-type binding (an `Int`, `Float`, or
/// `Decimal` value); `None` for non-numeric arms.
struct Numeric {
    decimal: Decimal,
}

impl Numeric {
    fn as_i64(&self) -> i64 {
        use rust_decimal::prelude::ToPrimitive;
        self.decimal.to_i64().unwrap_or(0)
    }
    fn as_f64(&self) -> f64 {
        use rust_decimal::prelude::ToPrimitive;
        self.decimal.to_f64().unwrap_or(0.0)
    }
    fn as_decimal(&self) -> Option<Decimal> {
        Some(self.decimal)
    }
}

fn numeric_for(v: &Value) -> Option<Numeric> {
    v.as_decimal_for_bind().map(|decimal| Numeric { decimal })
}

fn db_err(e: postgres::Error) -> Error {
    // Postgres' top-level Display is just "db error"; surface the DbError detail
    // (the actual server message) so failures are diagnosable.
    let mut msg = e.to_string();
    if let Some(db) = e.as_db_error() {
        msg = format!("{msg}: {}", db.message());
    } else if let Some(src) = std::error::Error::source(&e) {
        msg = format!("{msg}: {src}");
    }
    Error::Database(msg)
}
