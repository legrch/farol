import { randomUUID } from "node:crypto";
import { BridgeError, RequestNotSentError } from "../bridge/errors";
import type { ComputerReadRequest, Json, Outcome } from "../bridge/wire";
import type { NativeRefusalReason } from "../ipc/operations/refusal";
import {
  createTotalOperationsRecorder,
  type OperationMetadata,
  type OperationsRecorder,
  type OperationStatement,
  type ExecutionReferences,
} from "./recorder";
import { namesDigest, resolveOperationEntries } from "./target";
import {
  OperationEntrySchema,
  WorkspaceReadDiagnosticSchema,
  type OperationEntry,
} from "../ipc/operations/row";
import {
  OperationsDiagnosticsSchema,
  rebuiltRows,
  type OperationRejection,
  type OperationsSnapshot,
} from "../ipc/operations/snapshot";

/** The Go core, which alone reads and writes the operations log. */
export type OperationsLink = Readonly<{
  request: (
    method: string,
    body: Json,
    options?: { timeoutMs?: number },
  ) => Promise<Outcome>;
}>;

type Labels = readonly { workspaceId: string; label: string }[];
type Counters = ReturnType<typeof emptyCounters>;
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

const batchEntries = 64;
// How many name changes wait to be told.
const waitingNames = 64;
// A batch and its frame stay under 32 KiB, so that writing one never makes
// another request see backpressure.
const batchBytes = 28 * 1024;
const identifierBound = 16384;
// How many operations under way a report names.
const reportedLifecycles = 4096;
// Losing a log call that records something ends the client (bridge/client.ts), so
// each gets as long as the client allows anything.
const callMs = 30000;
// How soon a request that was not taken is asked again while a caller waits.
const retakeMs = 25;
const lookupMs = 5000;
// How long the startup notice is asked for while no request is taken.
const noticeMs = 15000;
const maxRecentRejections = 5;
// The share of the queue that beginnings leave for ends.
const endShare = 16;

/** One event, or one change of the workspace names, in the order it happened. */
type Item = { workspaceId?: string; event: { kind: string } };
type Row = { item: Item; bytes: number };
type Waiting = Row | Readonly<{ labels: Labels }>;

function emptyCounters() {
  return {
    unmappedCodes: 0,
    rejectedMetadata: 0,
    recentRejections: [] as OperationRejection[],
    writeFailures: 0,
    droppedEntries: 0,
    unrecordedUncertainEntries: 0,
  };
}

/** Two sets of counts, the later rejections last. */
function counted(a: Counters, b: Counters): Counters {
  return {
    unmappedCodes: a.unmappedCodes + b.unmappedCodes,
    rejectedMetadata: a.rejectedMetadata + b.rejectedMetadata,
    recentRejections: [...a.recentRejections, ...b.recentRejections].slice(
      -maxRecentRejections,
    ),
    writeFailures: a.writeFailures + b.writeFailures,
    droppedEntries: a.droppedEntries + b.droppedEntries,
    unrecordedUncertainEntries:
      a.unrecordedUncertainEntries + b.unrecordedUncertainEntries,
  };
}

const sized = (item: Item) => Buffer.byteLength(JSON.stringify(item)) + 1;

/** A string the pipe can carry; anything else names no workspace. */
function identifier(value: unknown): string | undefined {
  if (value === undefined) return undefined;
  return typeof value === "string" &&
    value.length <= identifierBound &&
    !/\p{Cs}/u.test(value)
    ? value
    : "[unrepresentable]";
}

const same = (a: Labels, b: Labels) => JSON.stringify(a) === JSON.stringify(b);

/** Nothing was sent: this process had no room for the request, or no core
 * takes it. Asking again cannot repeat anything. */
const neverSent = (error: unknown) =>
  error instanceof RequestNotSentError ||
  (error instanceof BridgeError && error.state === "unavailable");

/** The pipe refused the request before any handler ran. */
const untaken = (outcome: Outcome) =>
  outcome.status === "unavailable" &&
  (outcome.code === "handler_backpressure" ||
    outcome.code === "capability_unavailable");

/** The recording side of the operations log. It reads and writes no file and
 * decides nothing of a row: the Go core does both. Recording never waits and
 * never fails the operation it records; events wait here in a bounded queue and
 * are sent in order, one batch at a time. A batch whose answer is not known is
 * counted as lost and is never sent again. */
export class OperationsStore implements OperationsRecorder {
  private readonly writer: string;
  private counters = emptyCounters();
  private readonly queue: Waiting[] = [];
  // The events that wait, those in flight included.
  private rows = 0;
  private pendingBytes = 0;
  private inFlight = 0;
  // Batches the log owner could not write; it has counted what they held.
  private unkept = 0;
  private currentLabels: Labels | undefined;
  // Rows resolved here: of which rows of the log, under which names.
  private resolved:
    | Readonly<{
        of: LogRead["rows"];
        names: string;
        rows: readonly OperationEntry[];
      }>
    | undefined;
  private labelRefreshSequence = 0;
  private sending: Promise<boolean> | undefined;
  private scheduled: NodeJS.Immediate | undefined;
  private retry: NodeJS.Timeout | undefined;
  private closed = false;
  private final: Promise<boolean> | undefined;
  private readonly activeLifecycles = new Set<string>();
  private diagnosticsDirty = false;
  // The counts the log last confirmed it saved.
  private savedCounts = JSON.stringify(
    counted(emptyCounters(), emptyCounters()),
  );
  private cached: LogRead = {
    rows: [],
    corruptLines: 0,
    ...emptyCounters(),
  };
  private reading: Promise<LogRead> | undefined;
  private readonly recorder = createTotalOperationsRecorder(
    {
      begin: (metadata) => this.beginEntry(metadata),
      beginExecution: (metadata, references) =>
        this.beginEntry(metadata, references),
      record: (metadata, outcome, code, durationMs) =>
        this.append(metadata, outcome, code, durationMs),
      setWorkspaceLabels: (workspaces) => this.updateLabels(workspaces),
    },
    () => {
      this.diagnosticsDirty = true;
      this.schedule();
    },
  );
  readonly begin = this.recorder.begin;
  readonly beginExecution = this.recorder.beginExecution;
  readonly record = this.recorder.record;
  readonly setWorkspaceLabels = this.recorder.setWorkspaceLabels;
  constructor(
    private readonly link: () => OperationsLink | null | undefined,
    private readonly now = Date.now,
    private readonly queueLimit = 1024,
    private readonly queueByteLimit = 1024 * 1024,
    private readonly retryMs = 250,
  ) {
    this.writer = `${String(this.now()).padStart(13, "0")}-${randomUUID()}`;
  }
  private updateLabels(workspaces: Labels): void {
    if (this.closed) return;
    this.labelRefreshSequence++;
    const labels = workspaces
      .slice(0, 128)
      .map(({ workspaceId, label }) => ({ workspaceId, label }));
    // Changes with nothing recorded between them are one change.
    const tail = this.queue.at(-1);
    if (tail && "labels" in tail && this.queue.length > this.inFlight)
      this.queue.pop();
    // Equal neighbours are one change: the earlier one stands for both.
    const last = this.changes().at(-1);
    if (last === undefined || !same(this.named(last), labels))
      this.queue.push({ labels });
    while (this.changes().length > waitingNames) this.forgetName();
    this.currentLabels = labels;
    this.schedule();
  }
  /** Where the waiting name changes stand in the queue. */
  private changes(): number[] {
    return this.queue.flatMap((waiting, index) =>
      "labels" in waiting ? [index] : [],
    );
  }
  private named(index: number): Labels {
    return (this.queue[index] as { labels: Labels }).labels;
  }
  /** Gives up one waiting change: one that names no waiting row if there is
   * one, else the oldest, whose rows then name no workspace and are counted.
   * The last one is the current owner index and stays. */
  private forgetName(): void {
    const changes = this.changes();
    const rows = (n: number) =>
      this.queue
        .slice(changes[n]! + 1, changes[n + 1])
        .filter(
          (waiting): waiting is Row =>
            "item" in waiting && waiting.item.workspaceId !== undefined,
        );
    const open = changes
      .slice(0, -1)
      .flatMap((index, n) => (index >= this.inFlight ? [n] : []));
    const n = open.find((n) => !rows(n).length) ?? open[0]!;
    for (const row of rows(n)) {
      // As short as an identifier gets: the row does not grow.
      row.item = { ...row.item, workspaceId: "" };
      this.pendingBytes += sized(row.item) - row.bytes;
      row.bytes = sized(row.item);
      this.rejected(row.item.event.kind, "target.workspace");
    }
    this.queue.splice(changes[n]!, 1);
    const [before, after] = [changes[n - 1], this.changes()[n]];
    if (
      before !== undefined &&
      after !== undefined &&
      same(this.named(before), this.named(after))
    )
      this.queue.splice(after, 1);
  }
  /** The current owner label of one workspace, without IO. Unknown is undefined. */
  workspaceLabel(workspaceId: string): string | undefined {
    return this.currentLabels?.find(
      (entry) => entry.workspaceId === workspaceId,
    )?.label;
  }
  /** The owner index as the log holds it, for a process that does not tell it.
   * Unanswered keeps the names known, so none before the first answer. */
  async loadWorkspaceLabels(deadlineMs = 100, refresh = false): Promise<void> {
    const sequence = refresh ? ++this.labelRefreshSequence : 0;
    const labels = await this.within(this.readLabels(), deadlineMs, undefined);
    if (refresh) {
      if (labels && sequence === this.labelRefreshSequence && !this.closed)
        this.currentLabels = labels;
    } else this.currentLabels ??= labels;
  }
  /** Undefined where the log did not answer: not the same as no workspaces. */
  private async readLabels(): Promise<Labels | undefined> {
    try {
      const outcome = await this.call("operation.log.labels", {});
      if (outcome.status !== "ok") return undefined;
      const { workspaces } = outcome.data as unknown as {
        workspaces: readonly { id: string; label: string }[];
      };
      return workspaces.map(({ id, label }) => ({ workspaceId: id, label }));
    } catch {
      return undefined;
    }
  }
  private async within<T>(
    work: Promise<T>,
    deadlineMs: number,
    late: T,
  ): Promise<T> {
    let timer: NodeJS.Timeout | undefined;
    try {
      return await Promise.race([
        work,
        new Promise<T>((resolve) => {
          timer = setTimeout(() => resolve(late), Math.max(0, deadlineMs));
        }),
      ]);
    } finally {
      clearTimeout(timer);
    }
  }
  private call(method: string, body: Json): Promise<Outcome> {
    const link = this.link();
    return link
      ? link.request(method, body, { timeoutMs: callMs })
      : Promise.reject(new BridgeError("unavailable", "backend_unavailable"));
  }
  private beginEntry(
    metadata: OperationMetadata,
    references?: ExecutionReferences,
  ) {
    const id = randomUUID();
    const requestedAt = this.now();
    this.append(
      metadata,
      "pending",
      null,
      0,
      { id, phase: "started" },
      references,
      requestedAt,
    );
    this.activeLifecycles.add(id);
    let observed = false;
    return (
      said: OperationStatement,
      code: string | null,
      durationMs: number,
      reason?: NativeRefusalReason,
    ) => {
      if (observed) return;
      observed = true;
      this.activeLifecycles.delete(id);
      this.append(
        metadata,
        said,
        code,
        durationMs,
        { id, phase: "observed" },
        references,
        requestedAt,
        reason,
      );
    };
  }
  private lost(count: number): void {
    this.counters.droppedEntries += count;
    this.counters.unrecordedUncertainEntries += count;
    this.diagnosticsDirty = true;
  }
  private append(
    metadata: OperationMetadata,
    said: OperationStatement,
    code: string | null,
    durationMs: number,
    lifecycle?: NonNullable<OperationEntry["lifecycle"]>,
    references?: ExecutionReferences,
    requestedAt?: number,
    reason?: NativeRefusalReason,
  ): void {
    const { workspace, ...target } = metadata.target;
    const workspaceId = identifier(workspace);
    const event = {
      ...metadata,
      target,
      at: this.now(),
      durationMs: Math.max(0, Math.round(durationMs)),
      ...(typeof said === "string"
        ? { stated: { outcome: said, code } }
        : said),
      ...(lifecycle ? { lifecycle } : {}),
      ...(references ? { execution: { ...references, requestedAt } } : {}),
      ...(reason ? { reason } : {}),
    };
    this.enqueue(
      { ...(workspaceId === undefined ? {} : { workspaceId }), event },
      lifecycle?.phase !== "started",
    );
  }
  /** A full queue loses what comes in. The last places are for ends and single
   * records, so that a burst of beginnings cannot push them out. */
  private enqueue(value: unknown, ends: boolean): void {
    const item = JSON.parse(JSON.stringify(value)) as Item;
    const bytes = sized(item);
    const room = (limit: number) =>
      ends ? limit : limit - Math.floor(limit / endShare);
    if (
      this.closed ||
      this.rows >= room(this.queueLimit) ||
      this.pendingBytes + bytes > room(this.queueByteLimit)
    ) {
      this.lost(1);
      this.schedule();
      return;
    }
    this.queue.push({ item, bytes });
    this.rows++;
    this.pendingBytes += bytes;
    this.schedule();
  }
  private get unsent(): boolean {
    return !!(this.queue.length || this.diagnosticsDirty);
  }
  private schedule(): void {
    if (this.sending || this.scheduled || this.retry || this.closed) return;
    this.scheduled = setImmediate(() => {
      this.scheduled = undefined;
      void this.send();
    });
  }
  private idle(): void {
    if (this.scheduled) clearImmediate(this.scheduled);
    clearTimeout(this.retry);
    this.scheduled = this.retry = undefined;
  }
  /** Sends what waits, in order. False means that nothing takes it now. */
  private send(): Promise<boolean> {
    this.idle();
    this.sending ??= this.drain()
      .catch(() => false)
      .then((taken) => {
        this.sending = undefined;
        if (this.unsent && taken) this.schedule();
        else if (this.unsent && !this.closed) {
          // Entries wait in the queue, within its bounds.
          this.retry = setTimeout(() => {
            this.retry = undefined;
            void this.send();
          }, this.retryMs);
          this.retry.unref();
        }
        return taken;
      });
    return this.sending;
  }
  private async drain(): Promise<boolean> {
    while (this.unsent) {
      if (!this.link()) return false;
      const next = this.queue[0];
      if (
        !(await (next && "labels" in next
          ? this.sendLabels(next.labels)
          : this.sendBatch()))
      )
        return false;
    }
    return true;
  }
  private async sendLabels(labels: Labels): Promise<boolean> {
    this.inFlight = 1;
    let outcome: Outcome | undefined;
    try {
      outcome = await this.call("operation.log.labels", {
        workspaces: labels.map(({ workspaceId, label }) => ({
          id: workspaceId,
          label,
        })),
      });
    } catch {
      // Asked again below: telling the names twice changes nothing.
    }
    this.inFlight = 0;
    // They wait until the log accepts them, and what was recorded after them
    // waits behind.
    if (
      !outcome ||
      outcome.status === "unknown" ||
      outcome.status === "unavailable"
    )
      return false;
    this.queue.shift();
    if (
      outcome.status !== "ok" ||
      !(outcome.data as unknown as { saved: boolean }).saved
    ) {
      this.counters.writeFailures++;
      this.diagnosticsDirty = true;
    }
    return true;
  }
  private nextBatch(): Row[] {
    const batch: Row[] = [];
    let bytes = 0;
    for (const waiting of this.queue) {
      if ("labels" in waiting || batch.length >= batchEntries) break;
      bytes += waiting.bytes;
      if (batch.length && bytes > batchBytes) break;
      batch.push(waiting);
    }
    return batch;
  }
  private async sendBatch(): Promise<boolean> {
    const batch = this.nextBatch();
    const diagnostics = this.unsaved();
    this.diagnosticsDirty = false;
    if (!batch.length && !diagnostics) return true;
    this.inFlight = batch.length;
    let outcome: Outcome | undefined;
    let sent = true;
    try {
      outcome = await this.call("operation.log.append", {
        writer: this.writer,
        ...(diagnostics ? { diagnostics } : {}),
        entries: batch.map(({ item }) => item) as unknown as Json[],
      });
    } catch (error) {
      sent = !neverSent(error);
    }
    this.inFlight = 0;
    if (!sent || (outcome && untaken(outcome))) {
      this.diagnosticsDirty ||= !!diagnostics;
      return false;
    }
    this.queue.splice(0, batch.length);
    this.rows -= batch.length;
    for (const { bytes } of batch) this.pendingBytes -= bytes;
    this.settle(batch.length, diagnostics, outcome);
    return true;
  }
  /** Counts what a sent batch lost on the way. None of it is sent again; what
   * the log owner refused or could not write, it counts itself. */
  private settle(
    count: number,
    sent: Counters | undefined,
    outcome: Outcome | undefined,
  ): void {
    if (outcome?.status !== "ok") {
      this.counters.writeFailures++;
      // Counts alone lose no event, and marking them unsent would ask again at
      // once, for ever. The next record or flush takes them.
      if (count) this.lost(count);
      return;
    }
    const answer = outcome.data as unknown as {
      entries: string[];
      saved: boolean;
    };
    if (sent && answer.saved) this.savedCounts = JSON.stringify(sent);
    // No busy retry on a failed disk: the next record or flush publishes it.
    if (answer.entries.includes("unknown")) this.unkept++;
    else if (sent && !answer.saved) this.counters.writeFailures++;
  }
  private rejected(kind: string, path = "(root)"): void {
    this.counters.rejectedMetadata++;
    this.counters.recentRejections = [
      ...this.counters.recentRejections,
      { kind, issues: [{ path, code: "custom" }] },
    ].slice(-maxRecentRejections);
    this.diagnosticsDirty = true;
  }
  private diagnostics(): Counters {
    return counted(
      { unmappedCodes: 0, ...this.recorder.diagnostics() },
      this.counters,
    );
  }
  /** What only this process knows of the log, for a report Go reads it into:
   * the name it records under, what it could not record and, until the last
   * flush began, what it still has under way. */
  own() {
    return {
      writer: this.writer,
      counters: this.diagnostics(),
      activeLifecycleIds: this.closed
        ? []
        : [...this.activeLifecycles].slice(0, reportedLifecycles),
    };
  }
  /** The counts to send: none while the log holds them as they are. */
  private unsaved(): Counters | undefined {
    const counts = this.diagnostics();
    return JSON.stringify(counts) === this.savedCounts ? undefined : counts;
  }
  private failures(): number {
    return this.diagnostics().writeFailures + this.unkept;
  }
  /** Waits before another attempt; false once the deadline leaves no time. */
  private async again(until: number): Promise<boolean> {
    if (performance.now() + retakeMs >= until) return false;
    await new Promise((resolve) => setTimeout(resolve, retakeMs));
    return true;
  }
  /** One request a caller waits for: while it is provably not taken it is asked
   * again until the deadline. Undefined confirms nothing. */
  private async ask(
    method: string,
    body: () => Json,
    until: number,
  ): Promise<Outcome | undefined> {
    for (;;) {
      try {
        const outcome = await this.call(method, body());
        if (!untaken(outcome)) return outcome;
      } catch (error) {
        if (!neverSent(error)) return undefined;
      }
      if (!this.link() || !(await this.again(until))) return undefined;
    }
  }
  /** Sends what waits and has the log owner store this writer's counts. */
  private async settleAll(closing: boolean, until: number): Promise<boolean> {
    const before = this.failures();
    // Left only when, in one look after every wait, no batch is being sent and
    // nothing waits: another waiter may have begun one meanwhile.
    for (;;) {
      if (this.sending) await this.sending;
      else if (!this.unsent) break;
      else if (
        !(await this.send()) &&
        !(this.link() && (await this.again(until)))
      )
        return false;
    }
    if (!this.link()) return !closing || this.failures() === before;
    let sent: Counters | undefined;
    const outcome = await this.ask(
      "operation.log.flush",
      () => {
        sent = this.unsaved();
        return {
          writer: this.writer,
          ...(sent ? { diagnostics: sent } : {}),
          ...(closing ? { closing: true } : {}),
        };
      },
      until,
    );
    if (outcome?.status !== "ok") return false;
    const answer = outcome.data as unknown as {
      saved: boolean;
      drained: boolean;
    };
    if (sent && answer.saved) this.savedCounts = JSON.stringify(sent);
    return answer.saved && answer.drained && this.failures() === before;
  }
  /** A referenced deadline bounds Quit even if an answer never arrives. */
  async flush(deadlineMs = 250): Promise<boolean> {
    const until = performance.now() + deadlineMs;
    return this.within(this.settleAll(false, until), deadlineMs, false);
  }
  /** The last flush of this process, taken once: a later call gets the same
   * answer. What is recorded after it is lost. */
  shutdown(deadlineMs = 250): Promise<boolean> {
    if (!this.final) {
      const until = performance.now() + deadlineMs;
      this.final = this.within(this.settleAll(true, until), deadlineMs, false);
      this.closed = true;
      this.idle();
    }
    return this.final;
  }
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
    const read = await this.within(this.reading, deadlineMs, {
      ...this.cached,
      // A deadline is not a failed write or a corrupt record.
      // Retain conservative lifecycle handling until the read ends.
      readPending: true,
    });
    const diagnostics = counted(read, this.diagnostics());
    // What runs is known here, not read from the log: a gap in the log, which
    // the counts say, hides none of it. Rows that are not current do.
    const untrusted =
      this.closed || read.readPending === true || read.readIncomplete === true;
    const told = {
      ...read,
      ...diagnostics,
      // Lifecycles still active are only claimed from a trustworthy read.
      activeLifecycleIds: untrusted
        ? []
        : [...this.activeLifecycles].slice(0, 20000),
    };
    const labels = this.currentLabels;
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
      if (this.queue.some((waiting) => "labels" in waiting) && this.link())
        await this.send();
      return await this.pages();
    } catch (error) {
      // The last good rows, which this answer does not replace.
      const last = { ...this.cached, readIncomplete: true };
      // With no core to take them, what waits here is missing from it.
      const gone =
        !this.link() ||
        (error instanceof BridgeError &&
          !(error instanceof RequestNotSentError) &&
          error.state === "unavailable");
      if (!gone) return last;
      return {
        ...last,
        droppedEntries: last.droppedEntries + this.rows,
        unrecordedUncertainEntries: last.unrecordedUncertainEntries + this.rows,
      };
    }
  }
  private async page(cursor: string | undefined) {
    const outcome = await this.call("operation.log.snapshot", {
      writer: this.writer,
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
    await this.ask(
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
    if (this.closed) return { status: "unavailable" };
    const until = performance.now() + lookupMs;
    // No view that misses this process's own records may prove anything.
    if (!(await this.flush(lookupMs))) return { status: "incomplete" };
    const outcome = await this.ask(
      "operation.log.lookup",
      // Always: a lookup proves something only over every count, and a saved
      // one may no longer be on disk.
      () => ({
        writer: this.writer,
        diagnostics: this.diagnostics(),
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
