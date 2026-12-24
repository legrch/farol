import { createHash, randomUUID } from "node:crypto";
import type { Json, Outcome } from "../../apps/desktop/bridge/wire";
import type { OperationsLink } from "../../apps/desktop/operations/store";
import { namesDigest } from "../../apps/desktop/operations/target";
import {
  OperationLabelSchema,
  OperationTargetSchema,
  type OperationEntry,
} from "../../apps/desktop/renderer/operations-contract";

// The operations log as the recording client sees it, held in memory. It keeps
// entries and answers reads, with deltas and names resolved as the core does;
// it is not the log's rules. Those live in Go and are
// tested there (apps/engine/modules/computer, `audit` packages). A row here holds what a
// sender stated; a row of a report says only that no statement was made.

export type FakeLogCall = Readonly<{ method: string; body: any }>;

export const identity = (id: string) =>
  createHash("sha256").update(id, "utf8").digest("hex");

export function answered(data: unknown): Outcome {
  return { status: "ok", data } as unknown as Outcome;
}

export type FakeLog = {
  readonly entries: OperationEntry[];
  readonly calls: FakeLogCall[];
  /** Replaces the answer of a call; undefined takes the call as usual. */
  intercept:
    ((method: string, body: any) => Promise<Outcome> | undefined) | undefined;
  /** Items as they were sent, in order. */
  sent: () => any[];
  take: (method: string, body: any) => Outcome;
  readonly link: OperationsLink;
};

export function fakeOperationsLog(): FakeLog {
  const entries: OperationEntry[] = [];
  const calls: FakeLogCall[] = [];
  const counters = new Map<string, any>();
  let labels: { id: string; label: string }[] = [];
  // The read answered last, the only one a delta builds on.
  let told: { revision: string; rows: string[] } = { revision: "", rows: [] };
  const row = (event: any) => ({
    id: randomUUID(),
    at: event.at,
    source: event.source,
    kind: event.kind,
    target: event.target,
    ...(event.requestId === undefined ? {} : { requestId: event.requestId }),
    outcome: event.stated?.outcome ?? "unknown",
    // A code outside the vocabulary would not be a row; the owner's word for
    // one stands in.
    code:
      event.stated?.code === "?"
        ? "provider_error"
        : (event.stated?.code ?? null),
    durationMs: event.durationMs,
    ...(event.lifecycle ? { lifecycle: event.lifecycle } : {}),
    ...(event.execution
      ? {
          schema: "farol.operation/2",
          operationRef: event.execution.operationRef,
          subjectRef: event.execution.subjectRef,
          timing: {
            requestedAt: event.execution.requestedAt,
            startedAt: null,
            endedAt: null,
          },
          exit: null,
          executionFacts: null,
        }
      : {}),
  });
  const resolved = (entry: any, workspaceId: string | undefined) => {
    const { workspace: _, relativePath, ...target } = entry.target;
    const known = labels.filter(({ id }) => id === workspaceId);
    return {
      ...entry,
      target: OperationTargetSchema.parse(
        workspaceId === undefined
          ? target
          : known.length === 1
            ? {
                ...target,
                workspace: known[0]!.label,
                workspaceIdentity: identity(workspaceId),
                ...(relativePath === undefined ? {} : { relativePath }),
              }
            : { ...target, workspace: "[unknown workspace]" },
      ),
    } as OperationEntry;
  };
  /** A row as it reads under the names told now: by identity, never by name. */
  const named = (entry: any) => {
    const { workspace, workspaceIdentity, relativePath, ...rest } =
      entry.target ?? {};
    const known = labels.filter(({ id }) => identity(id) === workspaceIdentity);
    const one = known.length === 1 ? known[0] : undefined;
    return {
      ...entry,
      target: {
        ...rest,
        ...(workspace === undefined
          ? {}
          : { workspace: one?.label ?? "[unknown workspace]" }),
        ...(one ? { workspaceIdentity } : {}),
        ...(one && relativePath !== undefined ? { relativePath } : {}),
      },
    };
  };
  /** The rows as a reader of `before` lacks them, as `[from, count]` runs and
   * rows; undefined where that is no shorter. */
  const lacking = (before: string[], rows: any[]) => {
    const places = new Map(before.map((row, place) => [row, place]));
    const parts: any[] = [];
    for (const row of rows) {
      const place = places.get(JSON.stringify(row));
      const run = parts.at(-1);
      if (place === undefined) parts.push(row);
      else if (Array.isArray(run) && run[0] + run[1] === place) run[1]++;
      else parts.push([place, 1]);
    }
    return parts.length < rows.length ? parts : undefined;
  };
  const settled = () => {
    const observed = new Set(
      entries.flatMap(({ lifecycle }) =>
        lifecycle?.phase === "observed" ? [lifecycle.id] : [],
      ),
    );
    return entries
      .filter(
        ({ lifecycle }) =>
          lifecycle?.phase !== "started" || !observed.has(lifecycle.id),
      )
      .sort((a, b) => a.at - b.at || 0);
  };
  const answer = (method: string, body: any): Outcome => {
    if (method === "operation.log.interrupted")
      return answered({ recorded: false });
    if (method === "operation.log.append") {
      if (body.diagnostics) counters.set(body.writer, body.diagnostics);
      for (const item of body.entries)
        entries.push(resolved(row(item.event), item.workspaceId));
      return answered({
        entries: body.entries.map(() => "kept"),
        saved: true,
      });
    }
    if (method === "operation.log.labels") {
      if (body.workspaces)
        labels = body.workspaces.map(({ id, label }: any) => ({
          id,
          label: OperationLabelSchema.parse(label),
        }));
      return answered({ workspaces: labels, saved: true });
    }
    if (method === "operation.log.flush") {
      if (body.diagnostics) counters.set(body.writer, body.diagnostics);
      return answered({ saved: true, drained: true });
    }
    if (method === "operation.log.snapshot") {
      const others = [...counters].filter(([writer]) => writer !== body.writer);
      const sum = (key: string) =>
        others.reduce((total, [, value]) => total + value[key], 0);
      const rows = settled().map(named);
      const revision = identity(JSON.stringify([rows, others]));
      const unchanged = body.known === revision;
      const delta =
        !unchanged && body.known && body.known === told.revision
          ? lacking(told.rows, rows)
          : undefined;
      told = { revision, rows: rows.map((row) => JSON.stringify(row)) };
      return answered({
        revision,
        names: namesDigest(
          labels.map(({ id, label }) => ({ workspaceId: id, label })),
        ),
        unchanged,
        ...(delta ? { since: body.known } : {}),
        entries: unchanged ? [] : (delta ?? rows),
        diagnostics: {
          unmappedCodes: sum("unmappedCodes"),
          rejectedMetadata: sum("rejectedMetadata"),
          recentRejections: others
            .flatMap(([, value]) => value.recentRejections)
            .slice(-5),
          writeFailures: sum("writeFailures"),
          droppedEntries: sum("droppedEntries"),
          unrecordedUncertainEntries: sum("unrecordedUncertainEntries"),
        },
        corruptLines: 0,
        readIncomplete: false,
      });
    }
    return {
      status: "unavailable",
      code: "capability_unavailable",
    } as unknown as Outcome;
  };
  const log: FakeLog = {
    entries,
    calls,
    /** Replaces the answer of a call; undefined takes the call as usual. */
    intercept: undefined as
      ((method: string, body: any) => Promise<Outcome> | undefined) | undefined,
    sent: () =>
      calls.flatMap(({ method, body }) =>
        method === "operation.log.append" ? body.entries : [],
      ),
    take: answer,
    link: {
      request: async (method: string, body: Json): Promise<Outcome> => {
        const copy = JSON.parse(JSON.stringify(body));
        calls.push({ method, body: copy });
        return (await log.intercept?.(method, copy)) ?? answer(method, copy);
      },
    },
  };
  return log;
}
