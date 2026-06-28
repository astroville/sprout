//! Engine error type.
//!
//! `Error` covers engine-/load-/DB-level failures. Per `format.md` §5/§10 an
//! *entry* FAILED is **not** an `Err`: it is a reported [`crate::Outcome::Failed`]
//! that rolls back the file. `Err` is reserved for failures that abort the whole
//! apply (bad YAML, dependency cycle, missing dependency, bad `key` type, unknown
//! action, driver errors).

use thiserror::Error;

/// The crate result alias.
pub type Result<T> = std::result::Result<T, Error>;

/// Errors that abort an apply. Entry-level FAILED is a reported outcome, not an error.
#[derive(Debug, Error)]
pub enum Error {
    /// A seed file could not be parsed as YAML.
    #[error("failed to parse seed file '{file}': {source}")]
    YamlParse {
        /// The seed file name (extension stripped) or the manifest filename.
        file: String,
        /// The underlying parser error.
        source: serde_norway::Error,
    },

    /// The root of a seed file is not a mapping, or `seed` is malformed.
    #[error("invalid seed file '{file}': {message}")]
    InvalidSeedFile {
        /// The seed file name.
        file: String,
        /// What was wrong.
        message: String,
    },

    /// `key` was neither a string nor a list of strings (load-time hard error, §4.1).
    #[error("invalid 'key' in table '{table}': key must be a string or list of strings")]
    InvalidKeyType {
        /// The target table.
        table: String,
    },

    /// An `action` string that, after lowercasing, is not recognized (load-time hard error, §4.1).
    #[error("unknown action '{action}' in table '{table}'")]
    UnknownAction {
        /// The unknown action string.
        action: String,
        /// The target table.
        table: String,
    },

    /// A `dependsOn` cycle (load-time hard error, §13.5).
    #[error("circular dependency in seed files involving: {name}")]
    DependencyCycle {
        /// A file participating in the cycle.
        name: String,
    },

    /// A `dependsOn` target not present in the loaded set (load-time hard error, §13.5).
    #[error("seed file dependency not found: {name}")]
    DependencyNotFound {
        /// The missing dependency name.
        name: String,
    },

    /// A seed file named by the manifest could not be read.
    #[error("seed file not found: {path}")]
    SeedFileNotFound {
        /// The path that was attempted.
        path: String,
    },

    /// An I/O error while reading a seed file or manifest.
    #[error("io error reading '{path}': {source}")]
    Io {
        /// The path involved.
        path: String,
        /// The underlying I/O error.
        source: std::io::Error,
    },

    /// A database/driver error escaped the apply path.
    #[error("database error: {0}")]
    Database(String),
}
