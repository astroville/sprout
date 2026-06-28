// Engine errors. Two classes per format.md:
//   - Load-time hard errors (bad key type, unknown action, dependency cycle /
//     missing dependency) ABORT the whole load and reject from apply().
//   - Entry-level failures (missing key field, missing FK row, non-scalar FK
//     criterion) yield Outcome 'FAILED' and roll the file back (§10) — these are
//     carried on EntryResult.error, not thrown out of apply().

/** Base class for all Sprout engine errors. */
export class SproutError extends Error {
  constructor(message: string) {
    super(message);
    this.name = new.target.name;
  }
}

/** Load-time hard error: aborts the entire load (format.md §4, §13.5). */
export class LoadError extends SproutError {}

/** key is not a string or list of strings (format.md §4.1.1). */
export class BadKeyTypeError extends LoadError {}

/** action is not one of the four recognized values (format.md §4.1.6). */
export class UnknownActionError extends LoadError {}

/** A dependsOn cycle (format.md §13.5). */
export class DependencyCycleError extends LoadError {}

/** A dependsOn target not present in the loaded set (format.md §13.5). */
export class MissingDependencyError extends LoadError {}

/** Schema validation failed at load time (ts-lib-spec "ajv"). */
export class SchemaValidationError extends LoadError {}

/** Entry-level failure: yields FAILED → file rollback (carried, not thrown). */
export class EntryFailure extends SproutError {}

/** A required key field is absent from data (format.md §4.1.2). */
export class MissingKeyFieldError extends EntryFailure {
  constructor(table: string, field: string) {
    super(`missing key field "${field}" in data for table "${table}"`);
  }
}

/** An FK lookup matched no row (format.md §8). */
export class FkNotFoundError extends EntryFailure {
  constructor(table: string, criteria: Record<string, unknown>) {
    super(`FK lookup in "${table}" matched no row for ${JSON.stringify(criteria)}`);
  }
}

/** An FK criterion value is non-scalar (format.md §8). */
export class NonScalarCriterionError extends EntryFailure {
  constructor(table: string, field: string) {
    super(`non-scalar FK criterion "${field}" in lookup of "${table}"`);
  }
}
