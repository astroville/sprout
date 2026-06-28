//! Discovery, manifest parsing, LF-normalized MD5 checksum, YAML parsing into the
//! internal model, and the `dependsOn` depth-first topological sort.

use crate::error::{Error, Result};
use crate::value::Value;
use indexmap::IndexMap;
use md5::{Digest, Md5};
use std::collections::{HashMap, HashSet};

/// One seed action against a single logical row.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Action {
    /// Find-by-key, update-if-changed, insert-if-absent (the default).
    Upsert,
    /// Insert only; skip if the keyed row exists.
    Create,
    /// Delete by `match` if a matching row exists (`ensure_absent` is an alias).
    Delete,
}

/// A single parsed entry.
#[derive(Debug, Clone)]
pub struct SeedEntry {
    /// Target table.
    pub table: String,
    /// The action.
    pub action: Action,
    /// Identity column names in declaration order (empty for delete).
    pub key_fields: Vec<String>,
    /// Column -> value map for the write (upsert/create), document order.
    pub data: IndexMap<String, Value>,
    /// Identity column -> value for delete, document order.
    pub match_: IndexMap<String, Value>,
}

/// A parsed seed file.
#[derive(Debug, Clone)]
pub struct SeedFile {
    /// File name with the `.yaml`/`.yml` extension stripped.
    pub name: String,
    /// Lowercase-hex MD5 over LF-normalized bytes.
    pub checksum: String,
    /// Names of files this one depends on.
    pub depends_on: Vec<String>,
    /// Entries in document order (table order, then entry order within a table).
    pub entries: Vec<SeedEntry>,
}

/// Loads seed files from a base directory, ordering them by `dependsOn`.
pub struct Loader {
    base_path: std::path::PathBuf,
}

impl Loader {
    /// A loader rooted at `base_path` (the directory containing `seeds.list`).
    pub fn new(base_path: impl Into<std::path::PathBuf>) -> Self {
        Self {
            base_path: base_path.into(),
        }
    }

    /// Read `seeds.list`, parse each named file, and return them in execution
    /// order (depth-first topo-sort over `dependsOn`, manifest order as the
    /// tie-breaker). A missing manifest yields an empty result (a no-op apply).
    pub fn load(&self) -> Result<Vec<SeedFile>> {
        let manifest_path = self.base_path.join("seeds.list");
        let manifest = match std::fs::read_to_string(&manifest_path) {
            Ok(s) => s,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(Vec::new()),
            Err(e) => {
                return Err(Error::Io {
                    path: manifest_path.display().to_string(),
                    source: e,
                })
            }
        };
        let file_names = parse_manifest(&manifest);
        self.load_files(&file_names)
    }

    /// Parse the named files (relative to the base path) and topo-sort them.
    pub fn load_files(&self, file_names: &[String]) -> Result<Vec<SeedFile>> {
        let mut by_name: IndexMap<String, SeedFile> = IndexMap::new();
        for file_name in file_names {
            let path = self.base_path.join(file_name);
            let bytes = std::fs::read(&path).map_err(|e| {
                if e.kind() == std::io::ErrorKind::NotFound {
                    Error::SeedFileNotFound {
                        path: path.display().to_string(),
                    }
                } else {
                    Error::Io {
                        path: path.display().to_string(),
                        source: e,
                    }
                }
            })?;
            let name = strip_extension(file_name);
            let checksum = checksum(&bytes);
            let seed_file = parse(&name, checksum, &bytes)?;
            by_name.insert(seed_file.name.clone(), seed_file);
        }
        resolve_dependency_order(by_name)
    }
}

/// Parse the manifest text: trim each line; skip blanks and `#` comment lines.
fn parse_manifest(text: &str) -> Vec<String> {
    text.lines()
        .map(|l| l.trim())
        .filter(|l| !l.is_empty() && !l.starts_with('#'))
        .map(|l| l.to_string())
        .collect()
}

/// Strip a trailing `.yaml` or `.yml` (case-sensitive on the extension, §13.2).
fn strip_extension(file_name: &str) -> String {
    if let Some(stripped) = file_name.strip_suffix(".yaml") {
        stripped.to_string()
    } else if let Some(stripped) = file_name.strip_suffix(".yml") {
        stripped.to_string()
    } else {
        file_name.to_string()
    }
}

/// MD5 over LF-normalized bytes, lowercase hex (`format.md` §12). Convert every
/// `\r\n` and lone `\r` to `\n` before hashing; no other byte is altered.
pub fn checksum(content: &[u8]) -> String {
    let normalized = normalize_line_endings(content);
    let digest = Md5::digest(&normalized);
    let mut out = String::with_capacity(32);
    for b in digest {
        out.push_str(&format!("{b:02x}"));
    }
    out
}

fn normalize_line_endings(content: &[u8]) -> Vec<u8> {
    let mut out = Vec::with_capacity(content.len());
    let mut i = 0;
    while i < content.len() {
        let b = content[i];
        if b == b'\r' {
            out.push(b'\n');
            // Consume the LF of a CRLF pair.
            if i + 1 < content.len() && content[i + 1] == b'\n' {
                i += 1;
            }
        } else {
            out.push(b);
        }
        i += 1;
    }
    out
}

/// Parse one seed file from raw YAML bytes.
pub fn parse(name: &str, checksum: String, content: &[u8]) -> Result<SeedFile> {
    let root: serde_norway::Value =
        serde_norway::from_slice(content).map_err(|e| Error::YamlParse {
            file: name.to_string(),
            source: e,
        })?;

    let root_map = root.as_mapping().ok_or_else(|| Error::InvalidSeedFile {
        file: name.to_string(),
        message: "root must be a mapping".to_string(),
    })?;

    // dependsOn (optional list of strings).
    let mut depends_on = Vec::new();
    if let Some(deps) = root_map.get(serde_norway::Value::String("dependsOn".into())) {
        if let Some(list) = deps.as_sequence() {
            for d in list {
                depends_on.push(yaml_scalar_to_string(d));
            }
        }
    }

    // seed: mapping of table -> list of entries (required, but tolerate absent).
    let mut entries = Vec::new();
    if let Some(seed) = root_map.get(serde_norway::Value::String("seed".into())) {
        let seed_map = seed.as_mapping().ok_or_else(|| Error::InvalidSeedFile {
            file: name.to_string(),
            message: "'seed' must be a mapping".to_string(),
        })?;
        for (table_key, records) in seed_map {
            let table = yaml_scalar_to_string(table_key);
            let list = records
                .as_sequence()
                .ok_or_else(|| Error::InvalidSeedFile {
                    file: name.to_string(),
                    message: format!("'seed.{table}' must be a list of entries"),
                })?;
            for record in list {
                entries.push(parse_entry(&table, record)?);
            }
        }
    }

    Ok(SeedFile {
        name: name.to_string(),
        checksum,
        depends_on,
        entries,
    })
}

fn parse_entry(table: &str, record: &serde_norway::Value) -> Result<SeedEntry> {
    let map = record.as_mapping().ok_or_else(|| Error::InvalidSeedFile {
        file: table.to_string(),
        message: "each entry must be a mapping".to_string(),
    })?;

    // action (optional, default upsert; case-insensitive).
    let action = match map.get(serde_norway::Value::String("action".into())) {
        None => Action::Upsert,
        Some(v) => {
            let s = v
                .as_str()
                .ok_or_else(|| Error::UnknownAction {
                    action: yaml_scalar_to_string(v),
                    table: table.to_string(),
                })?
                .to_ascii_lowercase();
            match s.as_str() {
                "upsert" => Action::Upsert,
                "create" => Action::Create,
                "delete" | "ensure_absent" => Action::Delete,
                _ => {
                    return Err(Error::UnknownAction {
                        action: s,
                        table: table.to_string(),
                    })
                }
            }
        }
    };

    // key (string or list of strings; load-time hard error otherwise).
    let key_fields = match map.get(serde_norway::Value::String("key".into())) {
        None => Vec::new(),
        Some(serde_norway::Value::String(s)) => vec![s.clone()],
        Some(serde_norway::Value::Sequence(seq)) => {
            let mut fields = Vec::with_capacity(seq.len());
            for item in seq {
                match item.as_str() {
                    Some(s) => fields.push(s.to_string()),
                    None => {
                        return Err(Error::InvalidKeyType {
                            table: table.to_string(),
                        })
                    }
                }
            }
            fields
        }
        Some(_) => {
            return Err(Error::InvalidKeyType {
                table: table.to_string(),
            })
        }
    };

    let data = parse_value_map(map.get(serde_norway::Value::String("data".into())));
    let match_ = parse_value_map(map.get(serde_norway::Value::String("match".into())));

    Ok(SeedEntry {
        table: table.to_string(),
        action,
        key_fields,
        data,
        match_,
    })
}

/// Parse a YAML mapping into `IndexMap<String, Value>`, preserving document order.
/// A map-valued field becomes an [`Value::FkRef`]; everything else a scalar.
fn parse_value_map(node: Option<&serde_norway::Value>) -> IndexMap<String, Value> {
    let mut out = IndexMap::new();
    if let Some(serde_norway::Value::Mapping(m)) = node {
        for (k, v) in m {
            out.insert(yaml_scalar_to_string(k), yaml_to_value(v));
        }
    }
    out
}

/// Convert a YAML node into the internal [`Value`]. A mapping becomes an
/// [`Value::FkRef`] (FK directive); a sequence is treated as a stringified scalar
/// (not a valid seed value, but kept lossless for error reporting).
fn yaml_to_value(node: &serde_norway::Value) -> Value {
    match node {
        serde_norway::Value::Null => Value::Null,
        serde_norway::Value::Bool(b) => Value::Bool(*b),
        serde_norway::Value::Number(n) => {
            if let Some(i) = n.as_i64() {
                Value::Int(i)
            } else if let Some(f) = n.as_f64() {
                Value::Float(f)
            } else {
                Value::Str(n.to_string())
            }
        }
        serde_norway::Value::String(s) => Value::Str(s.clone()),
        serde_norway::Value::Mapping(m) => {
            let mut inner = IndexMap::new();
            for (k, v) in m {
                inner.insert(yaml_scalar_to_string(k), yaml_to_value(v));
            }
            Value::FkRef(inner)
        }
        serde_norway::Value::Sequence(_) | serde_norway::Value::Tagged(_) => {
            Value::Str(yaml_scalar_to_string(node))
        }
    }
}

/// Render a YAML scalar (used for keys, table names, dependsOn entries) as a string.
fn yaml_scalar_to_string(node: &serde_norway::Value) -> String {
    match node {
        serde_norway::Value::String(s) => s.clone(),
        serde_norway::Value::Bool(b) => b.to_string(),
        serde_norway::Value::Number(n) => n.to_string(),
        serde_norway::Value::Null => "null".to_string(),
        other => serde_norway::to_string(other)
            .unwrap_or_default()
            .trim()
            .to_string(),
    }
}

/// Depth-first topological sort over `dependsOn`. Manifest order seeds the DFS so
/// independent files keep manifest order. Cycles and missing deps are hard errors.
fn resolve_dependency_order(by_name: IndexMap<String, SeedFile>) -> Result<Vec<SeedFile>> {
    let mut result: Vec<String> = Vec::new();
    let mut visited: HashSet<String> = HashSet::new();
    let mut visiting: HashSet<String> = HashSet::new();
    let deps: HashMap<String, Vec<String>> = by_name
        .iter()
        .map(|(n, f)| (n.clone(), f.depends_on.clone()))
        .collect();

    for name in by_name.keys() {
        visit(name, &deps, &mut visited, &mut visiting, &mut result)?;
    }

    let mut by_name = by_name;
    Ok(result
        .into_iter()
        .map(|n| by_name.swap_remove(&n).expect("name visited from set"))
        .collect())
}

fn visit(
    name: &str,
    deps: &HashMap<String, Vec<String>>,
    visited: &mut HashSet<String>,
    visiting: &mut HashSet<String>,
    result: &mut Vec<String>,
) -> Result<()> {
    if visited.contains(name) {
        return Ok(());
    }
    if visiting.contains(name) {
        return Err(Error::DependencyCycle {
            name: name.to_string(),
        });
    }
    let file_deps = deps.get(name).ok_or_else(|| Error::DependencyNotFound {
        name: name.to_string(),
    })?;
    visiting.insert(name.to_string());
    for dep in file_deps {
        visit(dep, deps, visited, visiting, result)?;
    }
    visiting.remove(name);
    visited.insert(name.to_string());
    result.push(name.to_string());
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn crlf_and_lf_hash_identically() {
        let lf = b"a: 1\nb: 2\n";
        let crlf = b"a: 1\r\nb: 2\r\n";
        assert_eq!(checksum(lf), checksum(crlf));
        // 32-char lowercase hex.
        assert_eq!(checksum(lf).len(), 32);
        assert!(checksum(lf).chars().all(|c| c.is_ascii_hexdigit()));
    }

    #[test]
    fn lone_cr_normalized() {
        assert_eq!(checksum(b"a\rb"), checksum(b"a\nb"));
    }

    #[test]
    fn manifest_skips_comments_and_blanks() {
        let m = "# header\n\nV01.yaml\n  V02.yaml  \n#skip\n";
        assert_eq!(parse_manifest(m), vec!["V01.yaml", "V02.yaml"]);
    }

    #[test]
    fn strips_extensions() {
        assert_eq!(strip_extension("V01_seed.yaml"), "V01_seed");
        assert_eq!(strip_extension("V01_seed.yml"), "V01_seed");
        assert_eq!(strip_extension("V01_seed"), "V01_seed");
    }

    #[test]
    fn fk_directive_parses_as_fkref() {
        let yaml = b"seed:\n  product:\n    - key: code\n      data:\n        code: laptop\n        category:\n          code: electronics\n";
        let f = parse("x", checksum(yaml), yaml).unwrap();
        let entry = &f.entries[0];
        assert!(matches!(entry.data.get("category"), Some(Value::FkRef(_))));
        assert!(matches!(entry.data.get("code"), Some(Value::Str(_))));
        assert_eq!(entry.key_fields, vec!["code"]);
    }
}
