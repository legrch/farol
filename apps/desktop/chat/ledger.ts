import type {
  LedgerAnswer,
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
  "begin" | "intent" | "finish" | "acknowledge" | "recover" | "read"
>;

type NotDone = Exclude<LedgerAnswer<never>, { status: "done" }>;

/** An answer whose class a caller still needs, without what it carried. */
export type LedgerOutcome = Readonly<{ status: "done" }> | NotDone;

/**
 * Whether the one Send of an operation may go: done permits it. Refused wrote
 * and sent nothing, so the preview stands. Unknown means that the intent may be
 * stored, was stored by another call or Quit began: no Send follows, now or on a
 * repeat.
 */
export type SendPermit = LedgerOutcome;

export type OperationLedger = Readonly<
  Omit<LedgerBridge, "intent"> & {
    /** The permit of a check, asked directly before its click. */
    permit(operationId: string): Promise<SendPermit>;
    /**
     * Runs one command that writes, from before its first await to after its
     * last write and cleanup, which Quit waits for. Refused once Quit claimed.
     */
    operation<T>(run: () => Promise<T>, refused: () => T): Promise<T>;
    /**
     * A call of another owner of Go that writes this ledger, counted and waited
     * for as one of its own. Refused unsent once nothing more is taken.
     */
    owed<T>(send: () => Promise<LedgerAnswer<T>>): Promise<LedgerAnswer<T>>;
    /** An owed call that keeps a known result: a refusal of it is lost. */
    kept<T>(send: () => Promise<LedgerAnswer<T>>): Promise<LedgerAnswer<T>>;
    /**
     * Quit claimed: no command is admitted, no preview taken and no Send
     * permitted from here. What was admitted still writes its result.
     */
    stop(): void;
    /** False once Quit claimed: the last look before a permitted click. */
    open(): boolean;
    /**
     * The engine was replaced. Once every admitted command and call has ended,
     * so that nothing of the old one is counted or recovered over later, the new
     * one recovers both journals. Only two done answers end what was unproven
     * before them, not what a call leaves while they are asked; what Quit
     * claimed stays claimed. `current` throws once the engine it was made for
     * was given up on: nothing is asked or ended then.
     */
    reopen(
      fresh: boolean,
      current: () => void,
    ): Promise<
      Readonly<{
        task: LedgerAnswer<readonly OperationRecord[]>;
        deep: LedgerAnswer<readonly OperationRecord[]>;
      }>
    >;
    /**
     * Quit: resolves once `beside` and every admitted command have ended, for
     * what must take their last writes before it closes. Rejects when one has
     * not ended at the deadline, or `beside` rejected.
     */
    ended(deadlineAt: number, beside: Promise<void>): Promise<void>;
    /**
     * For an installed update: every call was answered, none may have left a
     * write unproven and Go still answers. Always so for a run that never
     * reached the ledger.
     */
    saved(): Promise<boolean>;
    /**
     * Quit: waits for `beside`, for the admitted commands and for the calls
     * under way, then takes no more. Rejects when one has not ended at the
     * deadline, a write is unproven or a result did not reach the ledger.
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
  // Calls answered unknown, and known results refused, of which the ledger
  // still holds only the intent. A reopen ends those counted before it asked.
  let unknowns = 0;
  let refusals = 0;
  let unknownsEnded = 0;
  let refusalsEnded = 0;
  const unconfirmed = () => unknowns > unknownsEnded;
  const lost = () => refusals > refusalsEnded;
  // Quit: nothing new is started, and later nothing at all is sent.
  let stopped = false;
  let sealed = false;
  const flying = new Set<Promise<unknown>>();
  const admitted = new Set<Promise<void>>();
  const none = { status: "refused", code: FAILED } as const;

  function call<T>(
    send: (go: LedgerBridge) => Promise<LedgerAnswer<T>>,
    writes = true,
  ): Promise<LedgerAnswer<T>> {
    const go = bridge();
    return go ? count(() => send(go), writes) : Promise.resolve(none);
  }

  function count<T>(
    send: () => Promise<LedgerAnswer<T>>,
    writes: boolean,
  ): Promise<LedgerAnswer<T>> {
    if (sealed) return Promise.resolve(none);
    const answer = send()
      // The bridge classifies its own failures; anything else may have been
      // sent.
      .catch((): LedgerAnswer<T> => ({ status: "unknown", code: FAILED }))
      .then((result) => {
        if (writes && result.status !== "refused") reached = true;
        if (writes && result.status === "unknown") unknowns += 1;
        return result;
      });
    flying.add(answer);
    void answer.then(() => flying.delete(answer));
    return answer;
  }

  // A result that did not reach the ledger is known here alone.
  async function kept<T>(
    send: () => Promise<LedgerAnswer<T>>,
  ): Promise<LedgerAnswer<T>> {
    const answer = await count(send, true);
    if (answer.status === "refused") refusals += 1;
    return answer;
  }

  async function settled(): Promise<void> {
    while (flying.size > 0) await Promise.all(flying);
  }

  async function commands(): Promise<void> {
    while (admitted.size > 0) await Promise.all(admitted);
  }

  // A command makes its calls one after another: both sets must be empty.
  // `close` takes no more in the tick that saw them so: nothing slips in
  // unwaited.
  async function idle(close = false): Promise<void> {
    while (admitted.size + flying.size > 0)
      await Promise.all([...admitted, ...flying]);
    if (close) sealed = true;
  }

  const recover = (deep: boolean, fresh: boolean) =>
    call<readonly OperationRecord[]>((go) => go.recover(deep, fresh));

  return {
    begin: async (operationId, test, appName) => {
      if (stopped) return none;
      const answer = await call((go) => go.begin(operationId, test, appName));
      // Quit claimed meanwhile: the record may be stored, and no page is to be
      // driven for it.
      return answer.status === "done" && stopped
        ? { status: "unknown", code: FAILED }
        : answer;
    },
    permit: async (operationId) => {
      if (stopped) return none;
      const answer = await call((go) => go.intent(operationId));
      if (answer.status === "refused") return answer;
      return answer.status === "done" && answer.value.granted && !stopped
        ? { status: "done" }
        : { status: "unknown", code: FAILED };
    },
    finish: (operationId, result) =>
      kept(() => {
        const go = bridge();
        return go ? go.finish(operationId, result) : Promise.resolve(none);
      }),
    operation: async (run, refused) => {
      if (stopped) return refused();
      let end!: () => void;
      const running = new Promise<void>((resolve) => (end = resolve));
      admitted.add(running);
      try {
        return await run();
      } finally {
        admitted.delete(running);
        end();
      }
    },
    acknowledge: (attempt, operationId) =>
      call((go) => go.acknowledge(attempt, operationId)),
    owed: (send) => count(send, true),
    kept,
    recover,
    reopen: async (fresh, current) => {
      await idle();
      current();
      const before = { unknowns, refusals };
      const task = await recover(false, fresh);
      current();
      const deep = await recover(true, fresh);
      current();
      if (task.status === "done" && deep.status === "done") {
        unknownsEnded = before.unknowns;
        refusalsEnded = before.refusals;
      }
      return { task, deep };
    },
    read: (attempt) => call((go) => go.read(attempt), false),
    stop: () => {
      stopped = true;
    },
    open: () => !stopped,
    ended: async (deadlineAt, beside) => {
      stopped = true;
      const [others] = await Promise.allSettled([beside]);
      await withinQuitDeadline(commands(), deadlineAt, FAILED);
      if (others.status === "rejected") throw others.reason;
    },
    saved: async () => {
      await settled();
      if (!reached) return true;
      // Go answers a read after the change it was running.
      const answer = await call((go) => go.read(null), false);
      return answer.status === "done" && !unconfirmed();
    },
    seal: async (deadlineAt, beside) => {
      stopped = true;
      // The tasks' saves end first, so a result their turns report still leaves.
      const [others] = await Promise.allSettled([beside]);
      try {
        await withinQuitDeadline(idle(true), deadlineAt, FAILED);
      } finally {
        sealed = true;
      }
      if (others.status === "rejected") throw others.reason;
      if (unconfirmed() || lost()) throw new Error(FAILED);
    },
  };
}
