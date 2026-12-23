import { randomUUID } from "node:crypto";
import { BridgeError, RequestNotSentError } from "../bridge/errors";
import type { ComputerReadRequest, Json, Outcome } from "../bridge/wire";
import type { NativeRefusalReason } from "../renderer/native-refusal";
import { createTotalOperationsRecorder } from "./recorder";
import { resolveOperationsSnapshot } from "./target";
import { buildEntry } from "./entry";
import {
  batchItem,
  planEviction,
  queuedEntry,
  type QueuedEntry,
} from "./queue";
import {
  OperationEntrySchema,
  OperationsDiagnosticsSchema,
  WorkspaceReadDiagnosticSchema,
  type OperationMetadata,
  type OperationEntry,
  type OperationRejection,
  type OperationsRecorder,
  type OperationsSnapshot,
  type ExecutionReferences,
} from "../renderer/operations-contract";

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
type LogRead = Omit<OperationsSnapshot, keyof Counters> & Counters;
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
// No workspace has this identifier, so the log shows its row as unknown. None
// is shorter, so giving a name up never grows the queue.
const unresolved = "";
// A batch and its frame stay under 32 KiB, so that writing one never makes
// another request see backpressure.
const batchBytes = 28 * 1024;
const identifierBound = 16384;
// A request that times out ends the whole pipe, so a log call gets as long as
// the pipe allows anything.
const callMs = 30000;
// How soon a request that was not taken is asked again while a caller waits.
const retakeMs = 25;
const lookupMs = 5000;
// How long the startup notice is asked for while no request is taken.
const noticeMs = 15000;
const maxRecentRejections = 5;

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

/** The recording side of the operations log. It reads and writes no file: the
 * Go core owns them. Recording never waits and never fails the operation it
 * records; entries wait here in a bounded queue and are sent in order, one
 * batch at a time. A batch whose answer is not known is counted as lost and is
 * never sent again. */
export class OperationsStore implements OperationsRecorder {
  private readonly writer: string;
  private counters = emptyCounters();
  private readonly queue: QueuedEntry[] = [];
  // Includes the batch in flight until it is answered.
  private pendingBytes = 0;
  private inFlight = 0;
  // Names not yet told, each with the last entry recorded before the change.
  // Entries are sent ahead of the names that follow them, as they happened.
  private names: { labels: Labels; after: number }[] = [];
  private sequence = 0;
  private currentLabels: Labels | undefined;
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
    entries: [],
    corruptLines: 0,
    ...emptyCounters(),
  };
  private revision: string | undefined;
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
    // Coalesced and bounded, sent before the entries that follow.
    const labels = workspaces
      .slice(0, 128)
      .map(({ workspaceId, label }) => ({ workspaceId, label }));
    // Changes with nothing recorded between them are one change.
    if (this.names.at(-1)?.after === this.sequence) this.names.pop();
    // Equal neighbours are one change: the earlier one stands for both.
    const last = this.names.at(-1);
    if (!last || !same(last.labels, labels))
      this.names.push({ labels, after: this.sequence });
    while (this.names.length > waitingNames) this.forgetName();
    this.currentLabels = labels;
    this.schedule();
  }
  /** The queued rows that are named by one waiting change. */
  private namedBy(index: number): QueuedEntry[] {
    const after = this.names[index]!.after;
    const until = this.names[index + 1]?.after ?? Infinity;
    return this.queue.filter(
      (item) =>
        item.workspaceId !== undefined &&
        item.sequence > after &&
        item.sequence <= until,
    );
  }
  /** Gives up one waiting change: one that names no queued row if there is
   * one, else the oldest, whose rows then name no workspace and are counted.
   * The last one is the current owner index and stays. */
  private forgetName(): void {
    const free = this.names
      .slice(0, -1)
      .findIndex((_, index) => !this.namedBy(index).length);
    const index = Math.max(free, 0);
    for (const item of this.namedBy(index)) {
      this.pendingBytes -= item.encoded.length;
      item.workspaceId = unresolved;
      item.encoded = queuedEntry(item.entry, unresolved).encoded;
      this.pendingBytes += item.encoded.length;
      this.rejected(item.entry.kind, "target.workspace");
      this.diagnosticsDirty = true;
    }
    this.names.splice(index, 1);
    const [before, after] = [this.names[index - 1], this.names[index]];
    if (before && after && same(before.labels, after.labels))
      this.names.splice(index, 1);
  }
  /** The current owner label of one workspace, without IO. Unknown is undefined. */
  workspaceLabel(workspaceId: string): string | undefined {
    return this.currentLabels?.find(
      (entry) => entry.workspaceId === workspaceId,
    )?.label;
  }
  /** The owner index as the log holds it, for a process that does not tell it.
   * Unanswered leaves all workspace names unresolved. */
  async loadWorkspaceLabels(deadlineMs = 100, refresh = false): Promise<void> {
    const sequence = refresh ? ++this.labelRefreshSequence : 0;
    const labels = await this.within(this.readLabels(), deadlineMs, []);
    if (refresh) {
      if (sequence === this.labelRefreshSequence && !this.closed)
        this.currentLabels = labels;
    } else this.currentLabels ??= labels;
  }
  private async readLabels(): Promise<Labels> {
    try {
      const outcome = await this.call("operation.log.labels", {});
      if (outcome.status !== "ok") return [];
      const { workspaces } = outcome.data as unknown as {
        workspaces: readonly { id: string; label: string }[];
      };
      return workspaces.map(({ id, label }) => ({ workspaceId: id, label }));
    } catch {
      return [];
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
      outcome: OperationEntry["outcome"],
      code: string | null,
      durationMs: number,
      reason?: NativeRefusalReason,
    ) => {
      if (observed) return;
      observed = true;
      this.activeLifecycles.delete(id);
      this.append(
        metadata,
        outcome,
        code,
        durationMs,
        {
          id,
          phase: "observed",
        },
        references,
        requestedAt,
        reason,
      );
    };
  }
  private lost(items: readonly QueuedEntry[]): void {
    this.counters.droppedEntries += items.length;
    this.counters.unrecordedUncertainEntries += items.filter(
      ({ droppable }) => !droppable,
    ).length;
    this.diagnosticsDirty = true;
  }
  private append(
    metadata: OperationMetadata,
    outcome: OperationEntry["outcome"],
    code: string | null,
    durationMs: number,
    lifecycle?: NonNullable<OperationEntry["lifecycle"]>,
    references?: ExecutionReferences,
    requestedAt?: number,
    reason?: NativeRefusalReason,
  ): void {
    const { workspace, ...target } = metadata.target;
    const entry = buildEntry({
      metadata: { ...metadata, target },
      id: randomUUID(),
      at: this.now(),
      outcome,
      code,
      durationMs,
      lifecycle,
      references,
      requestedAt,
      reason,
    });
    this.enqueue(queuedEntry(entry, identifier(workspace)));
  }
  private enqueue(item: QueuedEntry): void {
    const lifecycle = item.lifecycle;
    if (this.closed) {
      this.lost([item]);
      return;
    }
    this.schedule();
    // An oversized entry cannot fit even after eviction. Keep existing rows.
    if (item.encoded.length > this.queueByteLimit) {
      this.lost([item]);
      return;
    }
    const { victims, fits } = planEviction(
      this.queue,
      item,
      this.pendingBytes,
      this.queueLimit,
      this.queueByteLimit,
      this.inFlight,
    );
    if (!fits) {
      this.lost([item]);
      return;
    }
    for (const index of victims.reverse()) {
      const removed = this.queue.splice(index, 1);
      if (
        removed[0]!.lifecycle?.id === lifecycle?.id &&
        lifecycle?.phase === "observed"
      )
        removed[0]!.droppable = true;
      this.pendingBytes -= removed[0]!.encoded.length;
      this.lost(removed);
    }
    item.sequence = ++this.sequence;
    this.queue.push(item);
    this.pendingBytes += item.encoded.length;
    // A start becomes evictable only after its observation was admitted.
    // Otherwise a rejected observation could discard the sole pending record.
    if (item.droppable && lifecycle?.phase === "observed") {
      const start = this.queue.find(
        (q) =>
          q.lifecycle?.id === lifecycle.id && q.lifecycle.phase === "started",
      );
      if (start) start.droppable = true;
    }
  }
  private get unsent(): boolean {
    return !!(this.names.length || this.queue.length || this.diagnosticsDirty);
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
      const next = this.names[0];
      const due =
        next && !(this.queue[0] && this.queue[0].sequence <= next.after);
      if (!(await (due ? this.sendLabels() : this.sendBatch()))) return false;
    }
    return true;
  }
  private async sendLabels(): Promise<boolean> {
    const name = this.names.shift()!;
    const keep = () => {
      this.names.unshift(name);
      return false;
    };
    let outcome: Outcome | undefined;
    try {
      outcome = await this.call("operation.log.labels", {
        workspaces: name.labels.map(({ workspaceId, label }) => ({
          id: workspaceId,
          label,
        })),
      });
    } catch (error) {
      if (neverSent(error)) return keep();
    }
    // Telling the names again changes nothing, so they wait until the log
    // accepts them, and what was recorded after them waits behind.
    if (
      !outcome ||
      outcome.status === "unknown" ||
      outcome.status === "unavailable"
    )
      return keep();
    if (
      outcome.status !== "ok" ||
      !(outcome.data as unknown as { saved: boolean }).saved
    ) {
      this.counters.writeFailures++;
      this.diagnosticsDirty = true;
    }
    return true;
  }
  private nextBatch(): QueuedEntry[] {
    let count = 0;
    let bytes = 0;
    const until = this.names[0]?.after ?? Infinity;
    while (
      count < Math.min(this.queue.length, batchEntries) &&
      this.queue[count]!.sequence <= until
    ) {
      bytes += this.queue[count]!.encoded.length;
      if (count && bytes > batchBytes) break;
      count++;
    }
    return this.queue.splice(0, count);
  }
  private async sendBatch(): Promise<boolean> {
    const batch = this.nextBatch();
    const diagnostics = this.unsaved();
    if (!batch.length && !diagnostics) {
      this.diagnosticsDirty = false;
      return true;
    }
    this.diagnosticsDirty = false;
    this.inFlight = batch.length;
    const keep = () => {
      this.inFlight = 0;
      this.queue.unshift(...batch);
      this.diagnosticsDirty ||= !!diagnostics;
      return false;
    };
    let outcome: Outcome | undefined;
    try {
      outcome = await this.call("operation.log.append", {
        writer: this.writer,
        ...(diagnostics ? { diagnostics } : {}),
        entries: batch.map(
          (item) => batchItem(item.entry, item.workspaceId) as unknown as Json,
        ),
      });
    } catch (error) {
      if (neverSent(error)) return keep();
    }
    if (outcome && untaken(outcome)) return keep();
    this.inFlight = 0;
    for (const item of batch) this.pendingBytes -= item.encoded.length;
    this.settle(batch, diagnostics, outcome);
    return true;
  }
  /** Counts what a sent batch did not keep. None of it is sent again. */
  private settle(
    batch: readonly QueuedEntry[],
    sent: Counters | undefined,
    outcome: Outcome | undefined,
  ): void {
    const answer =
      outcome?.status === "ok"
        ? (outcome.data as unknown as { entries: string[]; saved: boolean })
        : undefined;
    if (sent && answer?.saved) this.savedCounts = JSON.stringify(sent);
    const lost = batch.filter((_, n) => answer?.entries[n] !== "kept");
    const refused = batch.filter((_, n) => answer?.entries[n] === "refused");
    for (const { entry } of refused) this.rejected(entry.kind);
    if (lost.length) {
      if (lost.length > refused.length) this.counters.writeFailures++;
      this.lost(lost);
    } else if (sent && !answer?.saved) {
      this.counters.writeFailures++;
      // No busy retry on a failed disk: the next record or flush publishes it.
    }
  }
  private rejected(kind: string, path = "(root)"): void {
    this.counters.rejectedMetadata++;
    this.counters.recentRejections = [
      ...this.counters.recentRejections,
      { kind, issues: [{ path, code: "custom" }] },
    ].slice(-maxRecentRejections);
  }
  private diagnostics(): Counters {
    return counted(this.recorder.diagnostics(), this.counters);
  }
  /** The counts to send: none while the log holds them as they are. */
  private unsaved(): Counters | undefined {
    const counts = this.diagnostics();
    return JSON.stringify(counts) === this.savedCounts ? undefined : counts;
  }
  private failures(): number {
    return this.diagnostics().writeFailures;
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
    const untrusted =
      this.closed ||
      read.readPending === true ||
      read.readIncomplete === true ||
      read.corruptLines > 0 ||
      diagnostics.writeFailures > 0 ||
      diagnostics.droppedEntries > 0;
    const snapshot: OperationsSnapshot = {
      ...read,
      ...diagnostics,
      // Lifecycles still active are only claimed from a trustworthy read.
      activeLifecycleIds: untrusted
        ? []
        : [...this.activeLifecycles].slice(0, 20000),
    };
    // Names told since the read apply to it too.
    return this.currentLabels
      ? resolveOperationsSnapshot(snapshot, this.currentLabels)
      : snapshot;
  }
  private async readLog(): Promise<LogRead> {
    try {
      // Names told and not yet sent would be missing from the answer.
      if (this.names.length && this.link()) await this.send();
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
        droppedEntries: last.droppedEntries + this.queue.length + this.inFlight,
        unrecordedUncertainEntries:
          last.unrecordedUncertainEntries +
          this.queue.filter(({ droppable }) => !droppable).length,
      };
    }
  }
  private async page(cursor: string | undefined) {
    const outcome = await this.call("operation.log.snapshot", {
      writer: this.writer,
      ...(cursor !== undefined
        ? { cursor }
        : this.revision !== undefined
          ? { known: this.revision }
          : {}),
    });
    if (outcome.status !== "ok") throw Error(outcome.code ?? outcome.status);
    return outcome.data as unknown as {
      revision: string;
      unchanged: boolean;
      entries: unknown[];
      next?: string;
      diagnostics?: unknown;
      corruptLines: number;
      readIncomplete: boolean;
    };
  }
  private async pages(): Promise<LogRead> {
    const first = await this.page(undefined);
    if (first.unchanged) return this.cached;
    const entries: OperationEntry[] = [];
    let corruptLines = first.corruptLines;
    for (let page = first; ; page = await this.page(page.next)) {
      for (const value of page.entries) {
        const entry = OperationEntrySchema.safeParse(value);
        if (entry.success) entries.push(entry.data);
        else corruptLines++;
      }
      if (page.next === undefined) break;
    }
    const read: LogRead = {
      entries,
      corruptLines,
      ...(first.readIncomplete ? { readIncomplete: true } : {}),
      ...OperationsDiagnosticsSchema.parse(first.diagnostics),
    };
    this.revision = first.revision;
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
