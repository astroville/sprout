//! Canonical-JSON `record_key` serialization (`format.md` §11.2).
//!
//! Keys appear in declaration order (NOT sorted): the identity map is an
//! order-preserving [`IndexMap`], and `serde_json` is compiled with
//! `preserve_order` so its object emission honors insertion order. No
//! insignificant whitespace; string values double-quoted with JSON escaping;
//! numbers in JSON numeric form.

use crate::value::Value;
use indexmap::IndexMap;
use serde_json::{Map, Value as Json};

/// Serialize an identity map to canonical JSON in declaration order.
pub fn to_canonical_json(identity: &IndexMap<String, Value>) -> String {
    let mut obj = Map::new();
    for (k, v) in identity {
        obj.insert(k.clone(), value_to_json(v));
    }
    // serde_json with preserve_order keeps insertion order; compact form has no
    // insignificant whitespace.
    serde_json::to_string(&Json::Object(obj)).unwrap_or_default()
}

fn value_to_json(v: &Value) -> Json {
    match v {
        Value::Null => Json::Null,
        Value::Bool(b) => Json::Bool(*b),
        Value::Int(i) => Json::Number((*i).into()),
        Value::Float(f) => serde_json::Number::from_f64(*f)
            .map(Json::Number)
            .unwrap_or(Json::Null),
        Value::Decimal(d) => {
            serde_json::Number::from_f64(d.to_string().parse::<f64>().unwrap_or(0.0))
                .map(Json::Number)
                .unwrap_or_else(|| Json::String(d.to_string()))
        }
        Value::Str(s) => Json::String(s.clone()),
        // FkRef never appears in an identity map (identity is key/match scalars).
        Value::FkRef(_) => Json::Null,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn single_key() {
        let mut m = IndexMap::new();
        m.insert("code".to_string(), Value::Str("electronics".into()));
        assert_eq!(to_canonical_json(&m), r#"{"code":"electronics"}"#);
    }

    #[test]
    fn composite_key_declaration_order_not_sorted() {
        let mut m = IndexMap::new();
        m.insert("tenant_id".to_string(), Value::Str("acme".into()));
        m.insert("code".to_string(), Value::Str("electronics".into()));
        assert_eq!(
            to_canonical_json(&m),
            r#"{"tenant_id":"acme","code":"electronics"}"#
        );
    }
}
