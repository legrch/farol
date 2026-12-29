import { vi } from "vitest";
import type {
  LedgerAnswer,
  OperationRecord,
} from "../../apps/desktop/bridge/chat/operation";
import type { LedgerBridge } from "../../apps/desktop/chat/task/ledger";

// Test-only. A scripted Go ledger: each call answers done unless the test gives
// its own, and is recorded. It stores nothing and judges nothing.
export function ledgerBridge(script: Partial<LedgerBridge> = {}) {
  const done = (value: unknown) => async () =>
    ({ status: "done", value }) as never;
  return {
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

  // The one record of the shared journal.
  let held: OperationRecord | null = null;
  const bridge: LedgerBridge = {
    acknowledge: (operationId) =>
      answer("acknowledge", () => {
        if (
          held?.operationId !== operationId ||
          held.phase !== "result_retained"
        )
          return null;
        held = { ...held, phase: "delivery_acknowledged", updatedAt: stamp };
        return held;
      }),
    recover: () =>
      answer("recover", () =>
        held?.phase === "result_retained" ? [held] : [],
      ),
    read: () =>
      answer<OperationRecord | null>("read", () => null).then((result) =>
        result.status === "refused" && !faults.has("read")
          ? { status: "done", value: held }
          : result,
      ),
  };

  return { bridge, calls, faults, record: () => held };
}
