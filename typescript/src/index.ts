// @sprout/seed — native TypeScript/Node implementation of the Sprout YAML
// database-seeding engine. Public API surface.

export { apply } from './apply.js';
export { sqliteAdapter } from './adapters/sqlite.js';
export { postgresAdapter } from './adapters/postgres.js';
export { mysqlAdapter, MYSQL_PRECISION_OPTIONS } from './adapters/mysql.js';
export { SqliteDialect, PostgresDialect, MySqlDialect } from './dialect.js';
export { SproutNumber } from './sprout-number.js';

export type { Dialect, ParamStyle } from './dialect.js';
export type { DatabaseAdapter, QueryResult } from './adapter.js';
export type {
  ApplyResult,
  FileResult,
  EntryResult,
  Outcome,
  SproutOptions,
} from './types.js';

// Value-equality + record_key helpers are exported so a conformance runner can
// reuse the EXACT engine canonicalization in its comparator (ts-lib-spec runner
// plan: "reusing the same decimal.js canonicalization the engine uses").
export { valueEqual, toCanonicalDecimal } from './value-equality.js';
export { recordKeyJSON } from './record-key.js';

export {
  SproutError,
  LoadError,
  BadKeyTypeError,
  UnknownActionError,
  DependencyCycleError,
  MissingDependencyError,
  SchemaValidationError,
} from './errors.js';
