import type { ComputerReadRequest } from "../bridge/wire";
import type { Labels, OperationsBuffer } from "./buffer";
import type { OperationsRecorder } from "./recorder";
import { OperationsQuery } from "./query";
import { OperationsWriter, within, type OperationsLink } from "./writer";

export type { OperationsLink } from "./writer";

/** The recording side of the operations log. It reads and writes no file and
 * decides nothing of a row: the Go core does both. Recording never waits and
 * never fails the operation it records; events wait here in a bounded queue and
 * are sent in order, one batch at a time. A batch whose answer is not known is
 * counted as lost and is never sent again. */
export class OperationsStore implements OperationsRecorder {
  private readonly writer: OperationsWriter;
  private readonly query: OperationsQuery;
  readonly begin: OperationsBuffer["begin"];
  readonly beginExecution: OperationsBuffer["beginExecution"];
  readonly record: OperationsBuffer["record"];
  readonly setWorkspaceLabels: OperationsBuffer["setWorkspaceLabels"];

  constructor(
    link: () => OperationsLink | null | undefined,
    now = Date.now,
    queueLimit = 1024,
    queueByteLimit = 1024 * 1024,
    retryMs = 250,
  ) {
    this.writer = new OperationsWriter(
      link,
      now,
      queueLimit,
      queueByteLimit,
      retryMs,
    );
    this.query = new OperationsQuery(this.writer);
    const { begin, beginExecution, record, setWorkspaceLabels } =
      this.writer.buffer;
    this.begin = begin;
    this.beginExecution = beginExecution;
    this.record = record;
    this.setWorkspaceLabels = setWorkspaceLabels;
  }

  own() {
    return this.writer.buffer.own();
  }

  workspaceLabel(workspaceId: string) {
    return this.writer.buffer.workspaceLabel(workspaceId);
  }

  /** The owner index as the log holds it, for a process that does not tell it.
   * Unanswered keeps the names known, so none before the first answer. */
  async loadWorkspaceLabels(deadlineMs = 100, refresh = false): Promise<void> {
    const sequence = refresh ? this.writer.buffer.beginRefresh() : undefined;
    const labels = await within(this.readLabels(), deadlineMs, undefined);
    this.writer.buffer.acceptLabels(labels, sequence);
  }
  /** Undefined where the log did not answer: not the same as no workspaces. */
  private async readLabels(): Promise<Labels | undefined> {
    try {
      const outcome = await this.writer.call("operation.log.labels", {});
      if (outcome.status !== "ok") return undefined;
      const { workspaces } = outcome.data as unknown as {
        workspaces: readonly { id: string; label: string }[];
      };
      return workspaces.map(({ id, label }) => ({ workspaceId: id, label }));
    } catch {
      return undefined;
    }
  }

  flush(deadlineMs = 250) {
    return this.writer.flush(deadlineMs);
  }

  shutdown(deadlineMs = 250) {
    return this.writer.shutdown(deadlineMs);
  }

  snapshot(deadlineMs = 100) {
    return this.query.snapshot(deadlineMs);
  }

  view(known: string, deadlineMs = 100) {
    return this.query.view(known, deadlineMs);
  }

  noticeInterrupted() {
    return this.query.noticeInterrupted();
  }

  lookupReadDiagnostic(requestId: string, read: ComputerReadRequest) {
    return this.query.lookupReadDiagnostic(requestId, read);
  }
}
