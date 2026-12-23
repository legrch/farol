import { vi } from "vitest";
import type {
  LedgerAnswer,
  OperationAttempt,
  OperationRecord,
} from "../../apps/desktop/bridge/operation";
import type { LedgerBridge } from "../../apps/desktop/chat/ledger";

// Test-only. A scripted Go ledger: each call answers done unless the test gives
// its own, and is recorded. It stores nothing and judges nothing.
export function ledgerBridge(script: Partial<LedgerBridge> = {}) {
  const done = (value: unknown) => async () =>
    ({ status: "done", value }) as never;
  return {
    prepare: vi.fn(script.prepare ?? done({})),
    intent: vi.fn(script.intent ?? done({ record: {}, granted: true })),
    retain: vi.fn(script.retain ?? done({})),
    acknowledge: vi.fn(script.acknowledge ?? done({})),
    discard: vi.fn(script.discard ?? done({})),
    recover: vi.fn(script.recover ?? done([])),
    read: vi.fn(script.read ?? done(null)),
  };
}

export type LedgerStep = keyof LedgerBridge;
// `refused` and `unknown` store nothing; `lost` stores and answers unknown.
export type LedgerFault = "refused" | "unknown" | "lost";

/**
 * A ledger in memory for the desktop's callers: only as much of the Go rules as
 * their order needs. The rules themselves are the Go tests', and the callers run
 * against the real core in tests/integration/chat-operation-ledger.test.ts.
 */
export function memoryLedger() {
  const records = new Map<string, OperationRecord>();
  const faults = new Map<LedgerStep, LedgerFault>();
  const calls: LedgerStep[] = [];
  const stamp = "2026-12-23T00:00:00.000Z";
  const key = (attempt: OperationAttempt) => attempt ?? "";

  function answer<T>(
    step: LedgerStep,
    work: () => T | null,
  ): Promise<LedgerAnswer<T>> {
    calls.push(step);
    const fault = faults.get(step);
    if (fault === "refused" || fault === "unknown")
      return Promise.resolve({
        status: fault,
        code: "CHATGPT_TASK_JOURNAL_FAILED",
      });
    const value = work();
    if (fault === "lost")
      return Promise.resolve({
        status: "unknown",
        code: "CHATGPT_TASK_JOURNAL_FAILED",
      });
    return Promise.resolve(
      value === null
        ? { status: "refused", code: "CHATGPT_TASK_JOURNAL_TRANSITION" }
        : { status: "done", value },
    );
  }

  // Moves the record of this operation on from one of the phases, or nothing.
  function move(
    attempt: OperationAttempt,
    operationId: string,
    from: readonly OperationRecord["phase"][],
    next: Partial<OperationRecord>,
  ): OperationRecord | null {
    const held = records.get(key(attempt));
    if (held?.operationId !== operationId || !from.includes(held.phase))
      return null;
    const record = { ...held, ...next, updatedAt: stamp };
    records.set(key(attempt), record);
    return record;
  }

  const bridge: LedgerBridge = {
    prepare: (attempt, operationId, kind) =>
      answer("prepare", () => {
        const held = records.get(key(attempt));
        if (held && (attempt || held.phase !== "delivery_acknowledged"))
          return null;
        const record: OperationRecord = {
          schema: 1,
          operationId,
          kind,
          phase: "prepared",
          createdAt: stamp,
          updatedAt: stamp,
          result: null,
        };
        records.set(key(attempt), record);
        return record;
      }),
    intent: (attempt, operationId) =>
      answer("intent", () => {
        const stored = records.get(key(attempt));
        if (stored?.phase === "dispatch_intent")
          return { record: stored, granted: false };
        const record = move(attempt, operationId, ["prepared"], {
          phase: "dispatch_intent",
        });
        return record && { record, granted: true };
      }),
    retain: (attempt, operationId, result, beforeDispatch) =>
      answer("retain", () =>
        move(
          attempt,
          operationId,
          [beforeDispatch ? "prepared" : "dispatch_intent"],
          {
            phase: "result_retained",
            result: {
              attachmentCount: 0,
              totalBytes: 0,
              stagingCleanup: null,
              ...result,
            },
          },
        ),
      ),
    acknowledge: (attempt, operationId) =>
      answer("acknowledge", () =>
        move(attempt, operationId, ["result_retained"], {
          phase: "delivery_acknowledged",
        }),
      ),
    discard: (attempt, operationId) =>
      answer("discard", () =>
        move(attempt, operationId, ["prepared"], {
          phase: "delivery_acknowledged",
        }),
      ),
    recover: (deep) =>
      answer("recover", () =>
        [...records].flatMap(([name, held]) =>
          (name !== "") === deep && held.phase === "result_retained"
            ? [held]
            : [],
        ),
      ),
    read: (attempt) =>
      answer<OperationRecord | null>("read", () => null).then((result) =>
        result.status === "refused" && !faults.has("read")
          ? { status: "done", value: records.get(key(attempt)) ?? null }
          : result,
      ),
  };

  return {
    bridge,
    calls,
    faults,
    record: (attempt: OperationAttempt) => records.get(key(attempt)) ?? null,
  };
}
