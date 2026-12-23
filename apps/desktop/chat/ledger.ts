import type {
  LedgerAnswer,
  OperationAttempt,
  OperationLedgerBridge,
  OperationRecord,
} from "../bridge/operation.ts";
import { withinQuitDeadline } from "../quit/drain";

// The ledger of one-shot ChatGPT operations is Go's: it decides them and writes
// their files. This is the desktop's side: which answer permits a Send, what a
// caller tells the owner when a call was not done, and what an update and Quit
// must wait for. Nothing here is sent twice.

export type LedgerBridge = Pick<
  OperationLedgerBridge,
  | "prepare"
  | "intent"
  | "retain"
  | "acknowledge"
  | "discard"
  | "recover"
  | "read"
>;

type NotDone = Exclude<LedgerAnswer<never>, { status: "done" }>;

/**
 * Whether the one Send of an operation may go: done permits it. Refused wrote
 * and sent nothing, so the preview stands. Unknown means that the intent may be
 * stored, was stored by another call or Quit began: no Send follows, now or on a
 * repeat.
 */
export type SendPermit = Readonly<{ status: "done" }> | NotDone;

export type OperationLedger = Readonly<
  Omit<LedgerBridge, "intent"> & {
    permit(attempt: OperationAttempt, operationId: string): Promise<SendPermit>;
    /** Quit claimed: no preview is taken and no Send permitted from here. */
    stop(): void;
    /**
     * For an installed update: every call was answered, none may have left a
     * write unproven and Go still answers. Always so for a run that never
     * reached the ledger.
     */
    saved(): Promise<boolean>;
    /**
     * Quit: waits for `beside` and for the calls under way, then takes no more.
     * Rejects when one is unanswered at the deadline or a write is unproven.
     */
    seal(deadlineAt: number, beside: Promise<void>): Promise<void>;
  }
>;

const FAILED = "CHATGPT_TASK_JOURNAL_FAILED";

/** What the owner is told of a call that was not done. */
export function ledgerFailure(
  answer: NotDone,
):
  | "CHATGPT_CONVERSATION_UNCONFIRMED"
  | "CHATGPT_TASK_PROMOTION_PENDING"
  | "CHATGPT_TASK_JOURNAL_FAILED" {
  if (answer.status !== "refused") return "CHATGPT_CONVERSATION_UNCONFIRMED";
  return answer.code === "CHATGPT_TASK_PROMOTION_PENDING"
    ? "CHATGPT_TASK_PROMOTION_PENDING"
    : FAILED;
}

export function createOperationLedger(
  bridge: () => LedgerBridge | null,
): OperationLedger {
  // A call of this run may have changed a file.
  let reached = false;
  // One was answered unknown.
  let unconfirmed = false;
  // Quit: nothing new is started, and later nothing at all is sent.
  let stopped = false;
  let sealed = false;
  const flying = new Set<Promise<unknown>>();
  const none = { status: "refused", code: FAILED } as const;

  function call<T>(
    send: (go: LedgerBridge) => Promise<LedgerAnswer<T>>,
    writes = true,
  ): Promise<LedgerAnswer<T>> {
    const go = bridge();
    if (!go || sealed) return Promise.resolve(none);
    const answer = send(go)
      // The bridge classifies its own failures; anything else may have been
      // sent.
      .catch((): LedgerAnswer<T> => ({ status: "unknown", code: FAILED }))
      .then((result) => {
        if (writes && result.status !== "refused") reached = true;
        if (writes && result.status === "unknown") unconfirmed = true;
        return result;
      });
    flying.add(answer);
    void answer.then(() => flying.delete(answer));
    return answer;
  }

  async function settled(): Promise<void> {
    while (flying.size > 0) await Promise.all(flying);
  }

  return {
    prepare: (attempt, operationId, kind) =>
      stopped
        ? Promise.resolve(none)
        : call((go) => go.prepare(attempt, operationId, kind)),
    permit: async (attempt, operationId) => {
      if (stopped) return none;
      const answer = await call((go) => go.intent(attempt, operationId));
      if (answer.status === "refused") return answer;
      return answer.status === "done" && answer.value.granted && !stopped
        ? { status: "done" }
        : { status: "unknown", code: FAILED };
    },
    retain: (attempt, operationId, result, beforeDispatch) =>
      call((go) => go.retain(attempt, operationId, result, beforeDispatch)),
    acknowledge: (attempt, operationId) =>
      call((go) => go.acknowledge(attempt, operationId)),
    discard: (attempt, operationId) =>
      call((go) => go.discard(attempt, operationId)),
    recover: (deep, fresh) =>
      call<readonly OperationRecord[]>((go) => go.recover(deep, fresh)),
    read: (attempt) => call((go) => go.read(attempt), false),
    stop: () => {
      stopped = true;
    },
    saved: async () => {
      await settled();
      if (!reached) return true;
      // Go answers a read after the change it was running.
      const answer = await call((go) => go.read(null), false);
      return answer.status === "done" && !unconfirmed;
    },
    seal: async (deadlineAt, beside) => {
      stopped = true;
      // The tasks' saves end first, so a result their turns report still leaves.
      const [others] = await Promise.allSettled([beside]);
      try {
        await withinQuitDeadline(settled(), deadlineAt, FAILED);
      } finally {
        sealed = true;
      }
      if (others.status === "rejected") throw others.reason;
      if (unconfirmed) throw new Error(FAILED);
    },
  };
}
