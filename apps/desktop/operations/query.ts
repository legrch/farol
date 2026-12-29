import { BridgeError, RequestNotSentError } from "../bridge/errors";
import type { ComputerReadRequest, Json } from "../bridge/wire";
import { namesDigest, resolveOperationEntries } from "./target";
import {
  OperationEntrySchema,
  WorkspaceReadDiagnosticSchema,
  type OperationEntry,
} from "../ipc/operations/row";
import {
  OperationsDiagnosticsSchema,
  rebuiltRows,
  type OperationsSnapshot,
} from "../ipc/operations/snapshot";
import { counted, emptyCounters, type Counters } from "./buffer";
import { type OperationsWriter, within } from "./writer";

/** The log as the core last answered it: its rows in their places, none where
 * one cannot be read, the revision that names them and, where the core answered
 * with one, the delta from the revision before. */
type LogRead = Omit<OperationsSnapshot, keyof Counters | "entries"> &
  Counters &
  Readonly<{
    rows: readonly (OperationEntry | null)[];
    revision?: string;
    since?: string;
    delta?: readonly unknown[];
    // The digest of the names the log resolved them under.
    names?: string | undefined;
  }>;
const readable = (rows: LogRead["rows"]) =>
  rows.filter((row): row is OperationEntry => row !== null);
type Lookup =
  | {
      status: "found";
      requestId: string;
      diagnostic: NonNullable<OperationEntry["readDiagnostic"]>;
    }
  | { status: "unavailable" | "incomplete" | "not_retained" };

const lookupMs = 5000;
// How long the startup notice is asked for while no request is taken.
const noticeMs = 15000;

/** A store's last log answer and the rows resolved under its local names. */
export class OperationsQuery {
  constructor(private readonly writer: OperationsWriter) {}
  // Rows resolved here: of which rows of the log, under which names.
  private resolved:
    | Readonly<{
        of: LogRead["rows"];
        names: string;
        rows: readonly OperationEntry[];
      }>
    | undefined;
  private cached: LogRead = {
    rows: [],
    corruptLines: 0,
    ...emptyCounters(),
  };
  private reading: Promise<LogRead> | undefined;
  /** Reads never wait for the queue. Slow reads return the last snapshot. */
  async snapshot(deadlineMs = 100): Promise<OperationsSnapshot> {
    const { rows, revision, since, delta, names, ...told } =
      await this.told(deadlineMs);
    return { ...told, entries: readable(rows) };
  }
  /** What a window that holds the revision `known` lacks of the snapshot: the
   * counts and what runs always, and of the rows none, the core's delta where
   * it builds on that revision, else all of them in their places. */
  async view(known: string, deadlineMs = 100) {
    const { rows, revision, since, delta, names, ...told } =
      await this.told(deadlineMs);
    // Nothing has been read: there are no rows to name.
    if (revision === undefined) return { ...told, entries: rows };
    if (known === revision) return { ...told, revision };
    return since !== undefined && known === since
      ? { ...told, revision, since, delta }
      : { ...told, revision, entries: rows };
  }
  private async told(
    deadlineMs: number,
  ): Promise<LogRead & Pick<OperationsSnapshot, "activeLifecycleIds">> {
    this.reading ??= this.readLog().finally(() => {
      this.reading = undefined;
    });
    const read = await within(this.reading, deadlineMs, {
      ...this.cached,
      // A deadline is not a failed write or a corrupt record.
      // Retain conservative lifecycle handling until the read ends.
      readPending: true,
    });
    const diagnostics = counted(read, this.writer.buffer.diagnostics());
    // What runs is known here, not read from the log: a gap in the log, which
    // the counts say, hides none of it. Rows that are not current do.
    const untrusted =
      this.writer.buffer.closed ||
      read.readPending === true ||
      read.readIncomplete === true;
    const told = {
      ...read,
      ...diagnostics,
      // Lifecycles still active are only claimed from a trustworthy read.
      activeLifecycleIds: untrusted
        ? []
        : [...this.writer.buffer.activeLifecycles].slice(0, 20000),
    };
    const labels = this.writer.buffer.currentLabels;
    if (!labels) return told;
    const names = namesDigest(labels);
    if (told.names === names) {
      // What was resolved here is not held past its use.
      this.resolved = undefined;
      return told;
    }
    // The log has not answered under these names, as while it stalls after a
    // rename. Its rows are resolved here, once for one set of rows and names,
    // and named by both.
    const { since: _, delta: __, revision, rows: of, ...rest } = told;
    if (this.resolved?.of !== of || this.resolved.names !== names)
      this.resolved = {
        of,
        names,
        rows: resolveOperationEntries(readable(of), labels),
      };
    return {
      ...rest,
      rows: this.resolved.rows,
      ...(revision === undefined ? {} : { revision: `${revision}/${names}` }),
    };
  }
  private async readLog(): Promise<LogRead> {
    try {
      // Names told and not yet sent would be missing from the answer.
      if (this.writer.buffer.namesPending && this.writer.link())
        await this.writer.send();
      return await this.pages();
    } catch (error) {
      // The last good rows, which this answer does not replace.
      const last = { ...this.cached, readIncomplete: true };
      // With no core to take them, what waits here is missing from it.
      const gone =
        !this.writer.link() ||
        (error instanceof BridgeError &&
          !(error instanceof RequestNotSentError) &&
          error.state === "unavailable");
      if (!gone) return last;
      return {
        ...last,
        droppedEntries: last.droppedEntries + this.writer.buffer.rows,
        unrecordedUncertainEntries:
          last.unrecordedUncertainEntries + this.writer.buffer.rows,
      };
    }
  }
  private async page(cursor: string | undefined) {
    const outcome = await this.writer.call("operation.log.snapshot", {
      writer: this.writer.buffer.writerId,
      ...(cursor !== undefined
        ? { cursor }
        : this.cached.revision !== undefined
          ? { known: this.cached.revision }
          : {}),
    });
    if (outcome.status !== "ok") throw Error(outcome.code ?? outcome.status);
    return outcome.data as unknown as {
      revision: string;
      names: string;
      unchanged: boolean;
      since?: string;
      entries: unknown[];
      next?: string;
      diagnostics?: unknown;
      corruptLines: number;
      readIncomplete: boolean;
    };
  }
  private async pages(): Promise<LogRead> {
    const first = await this.page(undefined);
    const { since, names } = first;
    // Names that change no row leave the revision as it was.
    if (first.unchanged)
      return this.cached.names === names
        ? this.cached
        : (this.cached = { ...this.cached, names });
    if (since !== undefined && since !== this.cached.revision)
      throw Error("OPERATION_SNAPSHOT_BASE");
    // The rows, or the parts of a delta, each row checked as it comes in.
    const answered: unknown[] = [];
    for (let page = first; ; page = await this.page(page.next)) {
      for (const value of page.entries) {
        if (since !== undefined && Array.isArray(value)) answered.push(value);
        else {
          const entry = OperationEntrySchema.safeParse(value);
          answered.push(entry.success ? entry.data : null);
        }
      }
      if (page.next === undefined) break;
    }
    const rows =
      since === undefined
        ? (answered as LogRead["rows"])
        : rebuiltRows(this.cached.rows, answered);
    const read: LogRead = {
      rows,
      corruptLines: first.corruptLines + rows.length - readable(rows).length,
      ...(first.readIncomplete ? { readIncomplete: true } : {}),
      ...OperationsDiagnosticsSchema.parse(first.diagnostics),
      revision: first.revision,
      names,
      ...(since === undefined ? {} : { since, delta: answered }),
    };
    this.cached = read;
    return read;
  }
  /** Has the log owner write the notice of an interrupted command, where it is
   * not there yet. A request whose answer is lost is not sent again. */
  async noticeInterrupted(): Promise<void> {
    await this.writer.ask(
      "operation.log.interrupted",
      () => ({}),
      performance.now() + noticeMs,
    );
  }
  /** Internal lookup only. The log owner checks the caller's current path
   * authority itself, before and after the search; this neither grants nor
   * infers it. */
  async lookupReadDiagnostic(
    requestId: string,
    read: ComputerReadRequest,
  ): Promise<Lookup> {
    if (this.writer.buffer.closed) return { status: "unavailable" };
    const until = performance.now() + lookupMs;
    // No view that misses this process's own records may prove anything.
    if (!(await this.writer.flush(lookupMs))) return { status: "incomplete" };
    const outcome = await this.writer.ask(
      "operation.log.lookup",
      // Always: a lookup proves something only over every count, and a saved
      // one may no longer be on disk.
      () => ({
        writer: this.writer.buffer.writerId,
        diagnostics: this.writer.buffer.diagnostics(),
        requestId,
        read: read as unknown as Json,
      }),
      until,
    );
    // A lookup the core would not serve is not a log without an answer: it
    // keeps its class and its code.
    if (
      (outcome?.status === "refused" || outcome?.status === "unknown") &&
      outcome.code
    )
      throw new BridgeError(outcome.status, outcome.code);
    if (outcome?.status !== "ok") return { status: "unavailable" };
    try {
      const answer = outcome.data as unknown as {
        status: Lookup["status"];
        stage?: string;
        reason?: string;
      };
      return answer.status === "found"
        ? {
            status: "found",
            requestId,
            diagnostic: WorkspaceReadDiagnosticSchema.parse({
              stage: answer.stage,
              reason: answer.reason,
            }),
          }
        : { status: answer.status };
    } catch {
      return { status: "unavailable" };
    }
  }
}
