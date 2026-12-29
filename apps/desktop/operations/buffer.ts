import { randomUUID } from "node:crypto";
import { z } from "zod";
import type { Outcome } from "../bridge/wire";
import type { OperationEntry } from "../ipc/operations/row";
import type { OperationRejection } from "../ipc/operations/snapshot";
import type { NativeRefusalReason } from "../ipc/operations/refusal";
import {
  createTotalOperationsRecorder,
  type OperationMetadata,
  type OperationsRecorder,
  type OperationStatement,
  type ExecutionReferences,
} from "./recorder";

export type Labels = readonly { workspaceId: string; label: string }[];
export type Counters = ReturnType<typeof emptyCounters>;
const receipt = z.object({
  entries: z.array(z.enum(["kept", "refused", "unknown"])),
  saved: z.boolean(),
});
const batchEntries = 64;
// How many name changes wait to be told.
const waitingNames = 64;
// A batch and its frame stay under 32 KiB, so that writing one never makes
// another request see backpressure.
const batchBytes = 28 * 1024;
const identifierBound = 16384;
// How many operations under way a report names.
const reportedLifecycles = 4096;
const maxRecentRejections = 5;
// The share of the queue that beginnings leave for ends.
const endShare = 16;

/** One event, or one change of the workspace names, in the order it happened. */
type Item = { workspaceId?: string; event: { kind: string } };
type Row = { item: Item; bytes: number };
type Waiting = Row | Readonly<{ labels: Labels }>;

export function emptyCounters() {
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
export function counted(a: Counters, b: Counters): Counters {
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

/** The ordered events, workspace names and diagnostics of a single writer. */
export class OperationsBuffer implements OperationsRecorder {
  readonly writerId: string;
  private counters = emptyCounters();
  private readonly queue: Waiting[] = [];
  // The events that wait, those in flight included.
  rows = 0;
  private pendingBytes = 0;
  private inFlight = 0;
  // The log owner counts the entries it refused or could not write.
  private unkept = 0;
  currentLabels: Labels | undefined;
  private labelRefreshSequence = 0;
  closed = false;
  readonly activeLifecycles = new Set<string>();
  private diagnosticsDirty = false;
  // The counts the log last confirmed it saved.
  private savedCounts = JSON.stringify(
    counted(emptyCounters(), emptyCounters()),
  );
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
    private readonly now: () => number,
    private readonly queueLimit: number,
    private readonly queueByteLimit: number,
    private readonly schedule: () => void,
  ) {
    this.writerId = `${String(this.now()).padStart(13, "0")}-${randomUUID()}`;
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

  beginRefresh(): number {
    return ++this.labelRefreshSequence;
  }
  acceptLabels(labels: Labels | undefined, sequence: number | undefined): void {
    if (sequence === undefined) this.currentLabels ??= labels;
    else if (labels && sequence === this.labelRefreshSequence && !this.closed)
      this.currentLabels = labels;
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
  get unsent(): boolean {
    return !!(this.queue.length || this.diagnosticsDirty);
  }

  get namesPending(): boolean {
    return this.queue.some((waiting) => "labels" in waiting);
  }
  nextLabels(): Labels | undefined {
    const next = this.queue[0];
    if (!next || !("labels" in next)) return undefined;
    this.inFlight = 1;
    return next.labels;
  }
  finishLabels(outcome: Outcome | undefined): boolean {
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
  beginBatch() {
    const batch = this.nextBatch();
    const diagnostics = this.unsaved();
    this.diagnosticsDirty = false;
    this.inFlight = batch.length;
    return { batch, diagnostics };
  }
  finishBatch(
    batch: Row[],
    diagnostics: Counters | undefined,
    outcome: Outcome | undefined,
    taken: boolean,
  ): boolean {
    this.inFlight = 0;
    if (!taken) {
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
    const answer =
      outcome?.status === "ok"
        ? receipt.safeParse(outcome.data).data
        : undefined;
    if (!answer || answer.entries.length !== count) {
      this.counters.writeFailures++;
      // Counts alone lose no event, and marking them unsent would ask again at
      // once, for ever. The next record or flush takes them.
      if (count) this.lost(count);
      return;
    }
    if (sent && answer.saved) this.confirm(sent);
    // No busy retry on a failed disk: the next record or flush publishes it.
    if (answer.entries.some((entry) => entry !== "kept")) this.unkept++;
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
  diagnostics(): Counters {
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
      writer: this.writerId,
      counters: this.diagnostics(),
      activeLifecycleIds: this.closed
        ? []
        : [...this.activeLifecycles].slice(0, reportedLifecycles),
    };
  }
  /** The counts to send: none while the log holds them as they are. */
  unsaved(): Counters | undefined {
    const counts = this.diagnostics();
    return JSON.stringify(counts) === this.savedCounts ? undefined : counts;
  }
  failures(): number {
    return this.diagnostics().writeFailures + this.unkept;
  }
  confirm(sent: Counters): void {
    this.savedCounts = JSON.stringify(sent);
  }
}
