import { expect, vi } from "vitest";
import type {
  CheckPage,
  LedgerAnswer,
  OperationAttempt,
  OperationRecord,
} from "../../apps/desktop/bridge/chat/operation";
import type { LedgerBridge } from "../../apps/desktop/chat/task/ledger";

// Test-only. A scripted Go ledger: each call answers done unless the test gives
// its own, and is recorded. It stores nothing and judges nothing.
export function ledgerBridge(script: Partial<LedgerBridge> = {}) {
  const done = (value: unknown) => async () =>
    ({ status: "done", value }) as never;
  return {
    begin: vi.fn(script.begin ?? done({ prompt: "prompt", appName: "Farol" })),
    intent: vi.fn(script.intent ?? done({ granted: true })),
    finish: vi.fn(script.finish ?? done({})),
    acknowledge: vi.fn(script.acknowledge ?? done({})),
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

  // The test supplies both sides independently. Never infer a verdict from the page.
  const defaults = {
    deltaCount: 0,
    observedCharacters: 0,
    notDispatched: false,
    intentRefused: false,
  };
  let expected: CheckPage = { ...defaults, phase: "submitted", event: "click" };
  let reply: {
    state: NonNullable<OperationRecord["result"]>["state"];
    code: string | null;
    cause?: string;
  } = { state: "send_requested", code: null };
  const bridge: LedgerBridge = {
    begin: (operationId, test, { appName, unread }) =>
      unread
        ? Promise.resolve({
            status: "refused",
            code: "CHATGPT_TASK_RESULT_UNREAD",
          } as const)
        : answer("begin", () => {
            if (records.has(operationId)) return null;
            records.set(operationId, {
              schema: 1,
              operationId,
              kind: "readonly",
              phase: "prepared",
              createdAt: stamp,
              updatedAt: stamp,
              result: null,
            });
            const app = appName ?? "Farol";
            return {
              prompt: `${test} check through ${app}: ${operationId}`,
              appName: app,
            };
          }),
    intent: (operationId) =>
      answer("intent", () => {
        if (records.get(operationId)?.phase === "dispatch_intent")
          return { granted: false };
        const record = move(operationId, operationId, ["prepared"], {
          phase: "dispatch_intent",
        });
        return record && { granted: true };
      }),
    finish: (operationId, page) => {
      expect.soft(page).toEqual(expected);
      return answer("finish", () => {
        const { state, code, cause } = reply;
        const record = move(
          operationId,
          operationId,
          ["prepared", "dispatch_intent"],
          {
            phase: "result_retained",
            result: {
              attachmentCount: 0,
              totalBytes: 0,
              stagingCleanup: null,
              state,
              code,
              deltaCount: page.deltaCount,
              observedCharacters: page.observedCharacters,
            },
          },
        );
        return record && { record, ...(cause ? { cause } : {}) };
      });
    },
    acknowledge: (attempt, operationId) =>
      answer("acknowledge", () =>
        move(attempt, operationId, ["result_retained"], {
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
    script(
      facts: Pick<CheckPage, "phase" | "event" | "intentRefused">,
      result: typeof reply,
    ) {
      expected = { ...defaults, ...facts };
      reply = result;
    },
    calls,
    faults,
    record: (attempt: OperationAttempt) => records.get(key(attempt)) ?? null,
  };
}
