using System;

namespace Sprout;

/// <summary>
/// Base type for load-time hard errors that abort the entire load (format.md §4,
/// §13.5). These are <em>not</em> per-entry FAILED outcomes; they surface as
/// exceptions from <c>Apply</c>/<c>ApplyAsync</c> before any entry runs.
/// </summary>
public class SproutLoadException : Exception
{
    public SproutLoadException(string message) : base(message) { }
    public SproutLoadException(string message, Exception inner) : base(message, inner) { }
}

/// <summary><c>key</c> is not a string or list of strings (format.md §4.1.1).</summary>
public sealed class BadKeyTypeException : SproutLoadException
{
    public BadKeyTypeException(string message) : base(message) { }
}

/// <summary>An <c>action</c> that is not one of the four recognized values (format.md §4.1.6).</summary>
public sealed class UnknownActionException : SproutLoadException
{
    public UnknownActionException(string message) : base(message) { }
}

/// <summary>A <c>dependsOn</c> cycle (format.md §13.5).</summary>
public sealed class DependencyCycleException : SproutLoadException
{
    public DependencyCycleException(string message) : base(message) { }
}

/// <summary>A <c>dependsOn</c> target not present in the loaded set (format.md §13.5).</summary>
public sealed class MissingDependencyException : SproutLoadException
{
    public MissingDependencyException(string message) : base(message) { }
}

/// <summary>
/// Base type for entry-level failures that produce a FAILED outcome and roll back
/// the file (format.md §10), rather than aborting the load.
/// </summary>
public class SproutEntryException : Exception
{
    public SproutEntryException(string message) : base(message) { }
    public SproutEntryException(string message, Exception inner) : base(message, inner) { }
}

/// <summary>A key field listed in <c>key</c> is missing from <c>data</c> (format.md §4.1.2).</summary>
public sealed class MissingKeyFieldException : SproutEntryException
{
    public MissingKeyFieldException(string table, string field)
        : base($"sprout: missing key field {field} in table {table}") { }
}

/// <summary>An FK lookup matched no row (format.md §8).</summary>
public sealed class ForeignKeyNotFoundException : SproutEntryException
{
    public ForeignKeyNotFoundException(string table)
        : base($"sprout: foreign key not found in table {table}") { }
}

/// <summary>An FK criterion value is non-scalar (a map or list) (format.md §8).</summary>
public sealed class NonScalarCriterionException : SproutEntryException
{
    public NonScalarCriterionException(string table, string field)
        : base($"sprout: non-scalar FK criterion {field} in table {table}") { }
}
