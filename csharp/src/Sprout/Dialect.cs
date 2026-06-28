using System.Collections.Generic;

namespace Sprout;

/// <summary>
/// The declarative paramstyle descriptor (dialect-seam §5). It names a style;
/// it never renders a token. Rendering is <see cref="IDialect.Placeholder"/>.
/// </summary>
public enum ParamStyle
{
    /// <summary><c>?</c> for every index; index ignored (SQLite, MySQL).</summary>
    PositionalAnonymous,

    /// <summary><c>$1 $2 $3</c>, 1-based (PostgreSQL native protocol).</summary>
    PositionalNumbered,

    /// <summary><c>@p1 / :p1</c>, 1-based, named (some .NET / Python drivers).</summary>
    Named,
}

/// <summary>
/// The dialect seam (dialect-seam §4): the five operations through which
/// database-engine-specific SQL is supplied to the portable engine. The engine
/// routes <em>all</em> dialect SQL through this interface and never bakes metadata
/// DDL, quote characters, or bind placeholders into the apply path.
/// </summary>
public interface IDialect
{
    /// <summary>
    /// Ordered, idempotent <c>CREATE TABLE IF NOT EXISTS</c> statements for
    /// <c>sprout_checksum</c> then <c>sprout_history</c>, in execution order
    /// (dialect-seam §4.1).
    /// </summary>
    IReadOnlyList<string> MetadataDdl();

    /// <summary>
    /// The identifier (table or column, already case-folded to lowercase per
    /// format.md §7) always quoted with the dialect's quote character, embedded
    /// quote characters escaped by doubling (dialect-seam §4.2).
    /// </summary>
    string Quote(string identifier);

    /// <summary>
    /// The rendered bind token for the <paramref name="index"/>-th parameter,
    /// where <paramref name="index"/> is 1-based, in this dialect's paramstyle
    /// (dialect-seam §4.3). This is the single SQL-render point for binds.
    /// </summary>
    string Placeholder(int index);

    /// <summary>
    /// The bare parameter name (without the SQL sigil) the provider binds against
    /// for the <paramref name="index"/>-th parameter. For named styles the engine
    /// sets <c>DbParameter.ParameterName</c> to this; for positional styles the
    /// value is unused but still well-defined. (.NET refinement: the engine binds
    /// named parameters everywhere to avoid positional-vs-named pitfalls.)
    /// </summary>
    string ParameterName(int index);

    /// <summary>The declarative paramstyle descriptor (dialect-seam §4.4).</summary>
    ParamStyle ParamStyle();

    /// <summary>A stable, lowercase dialect identifier (dialect-seam §4.5).</summary>
    string Name();
}
