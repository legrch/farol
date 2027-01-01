import type {
  LedgerAnswer,
  OperationLedgerBridge,
  OperationRecord,
} from "../../engine/bridge/chat/operation.ts";
import { withinQuitDeadline } from "../../host/quit/drain";

// The ledger of one-shot ChatGPT operations is Go's: it decides them and writes
// their files. This is the desktop's side: what a caller tells the owner when a
// call was not done, and what Quit must wait for. Nothing here is sent twice.

export type LedgerBridge = Pick<
  OperationLedgerBridge,
  "acknowledge" | "recover" | "read"
>;

type NotDone = Exclude<LedgerAnswer<never>, { status: "done" }>;

export type OperationLedger = Readonly<
  LedgerBridge & {
    /**
     * Runs one command that writes, from before its first await to after its
     * last write and cleanup, which Quit waits for. Refused once Quit claimed.
     */
    operation<T>(run: () => Promise<T>, refused: () => T): Promise<T>;
    /**
     * Quit claimed: no command is admitted, no preview taken and no Send
     * made from here. What was admitted still writes its result.
     */
    stop(): void;
    /** False once Quit claimed: the last look before a click. */
    open(): boolean;
    /**
     * The engine was replaced. Once every admitted command and call has ended,
     * so that nothing of the old one is counted or recovered over later, the new
     * one recovers the journal. Only a done answer ends what was unproven
     * before it, not what a call leaves while they are asked; what Quit
     * claimed stays claimed. `current` throws once the engine it was made for
     * was given up on: nothing is asked or ended then.
     */
    reopen(
      fresh: boolean,
      current: () => void,
    ): Promise<LedgerAnswer<readonly OperationRecord[]>>;
    /**
     * Quit: resolves once `beside` and every admitted command have ended, for
     * what must take their last writes before it closes. Rejects when one has
     * not ended at the deadline, or `beside` rejected.
     */
    ended(deadlineAt: number, beside: Promise<void>): Promise<void>;
    /**
     * Every call was answered, none may have left a
     * write unproven and Go still answers. Always so for a run that never
     * reached the ledger.
     */
    saved(): Promise<boolean>;
    /**
     * Quit: waits for `beside`, for the admitted commands and for the calls
     * under way, then takes no more. Rejects when one has not ended at the
     * deadline or a write is unproven.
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
  partition?: string,
): OperationLedger {
  // A call of this run may have changed a file.
  let reached = false;
  // Calls answered unknown, of which the ledger may still hold only the
  // intent. A reopen ends those counted before it asked.
  let unknowns = 0;
  let unknownsEnded = 0;
  const unconfirmed = () => unknowns > unknownsEnded;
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
        if (
          writes &&
          (result.status === "unknown" ||
            (result.status === "done" && result.observationUnknown))
        )
          unknowns += 1;
        return result;
      });
    flying.add(answer);
    void answer.then(() => flying.delete(answer));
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

  const recover = (fresh: boolean) =>
    call<readonly OperationRecord[]>((go) =>
      partition ? go.recover(fresh, partition) : go.recover(fresh),
    );

  return {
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
    acknowledge: (operationId) => call((go) => go.acknowledge(operationId)),
    recover,
    reopen: async (fresh, current) => {
      await idle();
      current();
      const before = unknowns;
      const answer = await recover(fresh);
      current();
      if (answer.status === "done") unknownsEnded = before;
      return answer;
    },
    read: () => call((go) => go.read(), false),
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
      const answer = await call((go) => go.read(), false);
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
      if (unconfirmed()) throw new Error(FAILED);
    },
  };
}
