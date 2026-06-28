using System.Collections.Generic;
using System.Data;
using System.Data.Common;
using System.Threading;
using System.Threading.Tasks;

namespace Sprout;

/// <summary>
/// The ADO.NET-native Sprout seeding engine. It accepts the host application's own
/// <see cref="IDbConnection"/> (and optionally an <see cref="IDbTransaction"/>), runs
/// each seed file in a transaction (joining the caller's when supplied), and returns
/// per-file/per-entry results. It conforms to <c>/spec/format.md</c> and the shared
/// conformance corpus.
/// </summary>
/// <remarks>
/// <para>
/// <b>Caller owns the connection.</b> The engine never opens, closes, or disposes the
/// connection (mirrors Java's <c>apply(connection)</c>).
/// </para>
/// <para>
/// <b>Async-primary, sync wrapper.</b> <see cref="ApplyAsync(IDbConnection, CancellationToken)"/>
/// is the single real code path; <see cref="Apply(IDbConnection)"/> is a thin
/// <c>GetAwaiter().GetResult()</c> wrapper. The async core uses
/// <c>ConfigureAwait(false)</c> throughout so the wrapper is deadlock-safe even from a
/// context-bearing thread.
/// </para>
/// </remarks>
public sealed class SproutEngine
{
    private readonly SproutOptions _options;
    private readonly Executor _executor;

    public SproutEngine(SproutOptions? options = null)
    {
        _options = options ?? new SproutOptions();
        _executor = new Executor(_options.Dialect, _options.RecordHistory);
    }

    // ---------------------------------------------------------------------
    // Async-primary surface
    // ---------------------------------------------------------------------

    /// <summary>
    /// Apply seeds against the caller's own open connection. The engine runs ONE
    /// TRANSACTION PER SEED FILE (format.md §10), committing each on success and
    /// rolling the whole file back on the first FAILED entry without writing the
    /// checksum.
    /// </summary>
    public async Task<SproutResult> ApplyAsync(IDbConnection connection, CancellationToken cancellationToken = default)
    {
        var files = Loader.LoadFromSource(_options);

        // Create the metadata tables once, outside any per-file transaction, so a file
        // that rolls back (§10) does not also drop the metadata DDL (format.md §11).
        await _executor.EnsureMetadataAsync(connection, null, cancellationToken).ConfigureAwait(false);

        var results = new List<FileResult>(files.Count);
        foreach (var file in files)
        {
            results.Add(await ApplyFileSelfTransactionAsync(connection, file, cancellationToken).ConfigureAwait(false));
        }
        return new SproutResult(results);
    }

    /// <summary>
    /// Apply seeds joining the caller's existing transaction. The engine runs all work
    /// on <paramref name="transaction"/> and NEVER begins, commits, or rolls it back —
    /// the caller owns the boundary. Per-file rollback is emulated with SAVEPOINTs.
    /// </summary>
    public async Task<SproutResult> ApplyAsync(
        IDbConnection connection, IDbTransaction transaction, CancellationToken cancellationToken = default)
    {
        var files = Loader.LoadFromSource(_options);

        await _executor.EnsureMetadataAsync(connection, transaction, cancellationToken).ConfigureAwait(false);

        var results = new List<FileResult>(files.Count);
        for (var i = 0; i < files.Count; i++)
        {
            results.Add(await ApplyFileJoinedTransactionAsync(connection, transaction, files[i], i, cancellationToken).ConfigureAwait(false));
        }
        return new SproutResult(results);
    }

    // ---------------------------------------------------------------------
    // Synchronous wrappers (one-line GetAwaiter().GetResult(); single async core)
    // ---------------------------------------------------------------------

    /// <summary>Synchronous wrapper over <see cref="ApplyAsync(IDbConnection, CancellationToken)"/> for startup/legacy callers.</summary>
    public SproutResult Apply(IDbConnection connection) =>
        ApplyAsync(connection).GetAwaiter().GetResult();

    /// <summary>Synchronous wrapper over the join-transaction overload.</summary>
    public SproutResult Apply(IDbConnection connection, IDbTransaction transaction) =>
        ApplyAsync(connection, transaction).GetAwaiter().GetResult();

    // ---------------------------------------------------------------------
    // Per-file transaction handling
    // ---------------------------------------------------------------------

    private async Task<FileResult> ApplyFileSelfTransactionAsync(
        IDbConnection connection, SeedFile file, CancellationToken ct)
    {
        var transaction = BeginTransaction(connection);
        var committed = false;
        try
        {
            // Checksum skip (§12), bypassed under force.
            if (!_options.ForceApply)
            {
                var stored = await _executor.StoredChecksumAsync(connection, transaction, file.Name, ct).ConfigureAwait(false);
                if (stored.Found && stored.Checksum == file.Checksum)
                {
                    transaction.Commit();
                    committed = true;
                    return new FileResult(file.Name, success: true, skipped: true, new List<EntryResult>());
                }
            }

            var (entries, success) = await _executor.ExecuteEntriesAsync(connection, transaction, file, ct).ConfigureAwait(false);
            if (!success)
            {
                // First FAILED entry: roll back, do not write checksum (§10).
                return new FileResult(file.Name, success: false, skipped: false, entries);
            }

            await _executor.UpsertChecksumAsync(connection, transaction, file.Name, file.Checksum, ct).ConfigureAwait(false);
            transaction.Commit();
            committed = true;
            return new FileResult(file.Name, success: true, skipped: false, entries);
        }
        finally
        {
            if (!committed)
            {
                transaction.Rollback();
            }
            transaction.Dispose();
        }
    }

    private async Task<FileResult> ApplyFileJoinedTransactionAsync(
        IDbConnection connection, IDbTransaction transaction, SeedFile file, int index, CancellationToken ct)
    {
        var savepoint = "sprout_file_" + index;

        if (!_options.ForceApply)
        {
            var stored = await _executor.StoredChecksumAsync(connection, transaction, file.Name, ct).ConfigureAwait(false);
            if (stored.Found && stored.Checksum == file.Checksum)
            {
                return new FileResult(file.Name, success: true, skipped: true, new List<EntryResult>());
            }
        }

        await ExecRawAsync(connection, transaction, "SAVEPOINT " + savepoint, ct).ConfigureAwait(false);

        var (entries, success) = await _executor.ExecuteEntriesAsync(connection, transaction, file, ct).ConfigureAwait(false);
        if (!success)
        {
            await ExecRawAsync(connection, transaction, "ROLLBACK TO SAVEPOINT " + savepoint, ct).ConfigureAwait(false);
            await ExecRawAsync(connection, transaction, "RELEASE SAVEPOINT " + savepoint, ct).ConfigureAwait(false);
            return new FileResult(file.Name, success: false, skipped: false, entries);
        }

        await _executor.UpsertChecksumAsync(connection, transaction, file.Name, file.Checksum, ct).ConfigureAwait(false);
        await ExecRawAsync(connection, transaction, "RELEASE SAVEPOINT " + savepoint, ct).ConfigureAwait(false);
        return new FileResult(file.Name, success: true, skipped: false, entries);
    }

    private static IDbTransaction BeginTransaction(IDbConnection connection) => connection.BeginTransaction();

    private static async Task ExecRawAsync(
        IDbConnection connection, IDbTransaction transaction, string sql, CancellationToken ct)
    {
        using var command = connection.CreateCommand();
        command.CommandText = sql;
        command.Transaction = transaction;
        if (command is DbCommand dbCommand)
        {
            await dbCommand.ExecuteNonQueryAsync(ct).ConfigureAwait(false);
        }
        else
        {
            command.ExecuteNonQuery();
        }
    }
}
