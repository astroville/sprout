using System;
using System.Collections.Generic;
using System.Data;
using System.IO;
using System.Linq;

namespace Sprout.Conformance;

/// <summary>
/// Shared corpus location, case enumeration, and schema-exec helpers used by every
/// dialect harness (SQLite in-memory, live Postgres, live MySQL).
/// </summary>
internal static class CorpusSupport
{
    public static readonly string CorpusRoot = LocateCorpus();
    public static readonly string CasesRoot = Path.Combine(CorpusRoot, "cases");

    /// <summary>The case directory names in stable ordinal order, one per conformance case.</summary>
    public static IEnumerable<string> CaseNames() =>
        Directory.GetDirectories(CasesRoot)
            .OrderBy(d => d, StringComparer.Ordinal)
            .Select(Path.GetFileName)!;

    public static string SchemaPath(string fileName) => Path.Combine(CorpusRoot, fileName);

    /// <summary>Execute a schema script statement-by-statement (split on ';', comments stripped).</summary>
    public static void ExecSchema(IDbConnection connection, string schemaSql)
    {
        foreach (var raw in StripSqlComments(schemaSql).Split(';'))
        {
            var ddl = raw.Trim();
            if (ddl.Length == 0)
            {
                continue;
            }
            using var command = connection.CreateCommand();
            command.CommandText = ddl;
            command.ExecuteNonQuery();
        }
    }

    /// <summary>Execute one raw statement (used for per-case DROPs and FK-check toggles).</summary>
    public static void Exec(IDbConnection connection, string sql)
    {
        using var command = connection.CreateCommand();
        command.CommandText = sql;
        command.ExecuteNonQuery();
    }

    private static string StripSqlComments(string sql)
    {
        var lines = sql.Split('\n').Select(line =>
        {
            var idx = line.IndexOf("--", StringComparison.Ordinal);
            return idx >= 0 ? line[..idx] : line;
        });
        return string.Join("\n", lines);
    }

    private static string LocateCorpus()
    {
        // Walk up from the test assembly location to find /conformance.
        var dir = AppContext.BaseDirectory;
        for (var i = 0; i < 12 && dir != null; i++)
        {
            var candidate = Path.Combine(dir, "conformance", "schema.sql");
            if (File.Exists(candidate))
            {
                return Path.Combine(dir, "conformance");
            }
            dir = Path.GetDirectoryName(dir);
        }
        throw new DirectoryNotFoundException("conformance corpus not found walking up from " + AppContext.BaseDirectory);
    }
}
