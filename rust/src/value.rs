//! The internal dynamic value model and the `format.md` §6 value comparator.
//!
//! Java leans on `Object`/`Map` dynamism for seed values; Rust's static typing
//! forces an explicit model. [`Value`] is a closed enum with two roles:
//! bindable scalars (`Null`..`Str`) and the FK directive ([`Value::FkRef`]), a
//! map-valued `data` field that §8 resolves into a synthesized `<field>_id`
//! scalar **before** binding. After FK resolution the data map contains no
//! `FkRef`, so "is this a scalar or a map?" becomes a type-system guarantee.

use indexmap::IndexMap;
use rust_decimal::Decimal;
use std::str::FromStr;

/// The value space the engine operates on, parsed from YAML by the loader.
///
/// The engine never threads a raw `serde_norway::Value` through its logic; YAML
/// is normalized into this enum once, at parse time.
#[derive(Debug, Clone, PartialEq)]
pub enum Value {
    /// SQL NULL / YAML null.
    Null,
    /// Boolean scalar.
    Bool(bool),
    /// Integer scalar (YAML integers parse here).
    Int(i64),
    /// Floating-point scalar (YAML floats parse here).
    Float(f64),
    /// Exact base-10 decimal (driver reads of NUMERIC columns may normalize here).
    Decimal(Decimal),
    /// String scalar.
    Str(String),
    /// An FK directive: a map-valued `data` field. The table name is the field
    /// name (held by the caller); these scalar pairs are the AND-ed criteria.
    /// Valid only at top-level `data`; resolved away before binding (§8).
    FkRef(IndexMap<String, Value>),
}

impl Value {
    /// True for the bindable scalar arms (everything except [`Value::FkRef`]).
    pub fn is_scalar(&self) -> bool {
        !matches!(self, Value::FkRef(_))
    }

    /// Coerce a numeric scalar to an exact [`Decimal`] for binding to a NUMERIC /
    /// DECIMAL column (drivers whose NUMERIC param type rejects a raw `i64`/`f64`).
    /// Returns `None` for non-numeric arms.
    #[allow(dead_code)] // used only behind the `postgres` feature
    pub(crate) fn as_decimal_for_bind(&self) -> Option<Decimal> {
        self.as_decimal()
    }

    /// Coerce a numeric scalar to a [`Decimal`] for value comparison (§6). Returns
    /// `None` for non-numeric arms. Floats are routed through their shortest
    /// round-trippable string form to avoid binary-float drift, never compared as
    /// raw `f64`.
    fn as_decimal(&self) -> Option<Decimal> {
        match self {
            Value::Int(i) => Some(Decimal::from(*i)),
            Value::Decimal(d) => Some(*d),
            Value::Float(f) => {
                if f.is_finite() {
                    // `f64::to_string` produces the shortest round-trippable
                    // representation; parse that as an exact decimal.
                    Decimal::from_str(&f.to_string()).ok()
                } else {
                    None
                }
            }
            _ => None,
        }
    }
}

/// Value-based equality for change detection (`format.md` §6).
///
/// Both null -> equal; exactly one null -> change; both numeric -> compare by
/// numeric value (scale/trailing-zeros irrelevant); numeric vs string -> never
/// equal; string vs string -> exact; other scalars (bool) -> equality by value.
pub fn values_equal(old: &Value, new: &Value) -> bool {
    match (old, new) {
        (Value::Null, Value::Null) => true,
        (Value::Null, _) | (_, Value::Null) => false,
        _ => {
            // Both numeric -> compare via Decimal by value.
            if let (Some(a), Some(b)) = (old.as_decimal(), new.as_decimal()) {
                return a == b;
            }
            // One numeric, one not (string/bool) -> never equal across the boundary.
            let old_numeric = old.as_decimal().is_some();
            let new_numeric = new.as_decimal().is_some();
            if old_numeric != new_numeric {
                return false;
            }
            // Neither numeric: strings exact, bools by value, etc.
            match (old, new) {
                (Value::Str(a), Value::Str(b)) => a == b,
                (Value::Bool(a), Value::Bool(b)) => a == b,
                // Mixed non-numeric scalar types (e.g. bool vs string) are not equal.
                _ => false,
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn dec(s: &str) -> Value {
        Value::Decimal(Decimal::from_str(s).unwrap())
    }

    #[test]
    fn both_null_equal() {
        assert!(values_equal(&Value::Null, &Value::Null));
    }

    #[test]
    fn one_null_change() {
        assert!(!values_equal(&Value::Null, &Value::Int(1)));
        assert!(!values_equal(&Value::Str("x".into()), &Value::Null));
    }

    #[test]
    fn numeric_value_equality_ignores_scale() {
        assert!(values_equal(&Value::Int(1300), &dec("1300.00")));
        assert!(values_equal(&dec("1300"), &dec("1300.00")));
        assert!(values_equal(&Value::Float(1300.0), &dec("1300.00")));
        assert!(values_equal(&Value::Int(1300), &Value::Float(1.3e3)));
    }

    #[test]
    fn numeric_vs_string_never_equal() {
        assert!(!values_equal(&Value::Int(1300), &Value::Str("1300".into())));
        assert!(!values_equal(&Value::Str("1300".into()), &dec("1300.00")));
    }

    #[test]
    fn strings_exact() {
        assert!(values_equal(
            &Value::Str("a".into()),
            &Value::Str("a".into())
        ));
        assert!(!values_equal(
            &Value::Str("a".into()),
            &Value::Str("b".into())
        ));
    }

    #[test]
    fn bool_by_value() {
        assert!(values_equal(&Value::Bool(true), &Value::Bool(true)));
        assert!(!values_equal(&Value::Bool(true), &Value::Bool(false)));
        assert!(!values_equal(&Value::Bool(true), &Value::Int(1)));
    }
}
