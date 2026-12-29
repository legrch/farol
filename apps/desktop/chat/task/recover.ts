// ChatGPT state recovery at startup: the operation ledger's journals, which Go
// recovers once and before anything can send. Main keeps every owner; each step
// reports its outcome and no failure aborts startup, because each falls back to
// an empty state that the rest of the profile already handles. Nothing here
// retries.
//
import type { OperationRecord } from "../../bridge/chat/operation";
import { withinQuitDeadline } from "../../quit/drain";
import type { OperationLedger } from "./ledger";

/** Go returns the retained task even if its settings write failed. */
export async function recoverChatGptTask<Task>(
  ports: Readonly<{
    recover: () => Promise<Task | null>;
    setRecoverableTask: (task: Task | null) => void;
  }>,
): Promise<void> {
  let task: Task | null = null;
  try {
    task = await ports.recover();
  } catch {
    // The journal itself could not be read.
  }
  ports.setRecoverableTask(task);
}

/** The records a recovery answered; one that was not done is thrown. */
export async function recoveredOperations(
  ledger: Pick<OperationLedger, "recover">,
  deep: boolean,
  fresh: boolean,
): Promise<readonly OperationRecord[]> {
  const answer = await ledger.recover(deep, fresh);
  if (answer.status !== "done") throw new Error(answer.code);
  return answer.value;
}

/**
 * One recovery of a later engine, given up on after `ms`. Its waits may still
 * end then, with the next engine in place: from there on `current` throws, so
 * that it asks and writes nothing.
 */
export async function recoverWithin<T>(
  ms: number,
  code: string,
  run: (current: () => void) => Promise<T>,
): Promise<T> {
  let over = false;
  const current = () => {
    if (over) throw new Error(code);
  };
  try {
    return await withinQuitDeadline(run(current), Date.now() + ms, code);
  } finally {
    over = true;
  }
}

/** The two reads of a recovery out of one reopen, for a later engine. */
export function reopenedLedger(
  ledger: Pick<OperationLedger, "reopen">,
  current: () => void,
): Pick<OperationLedger, "recover"> {
  let reopened: ReturnType<OperationLedger["reopen"]> | undefined;
  return {
    recover: async (deep, fresh) => {
      const answers = await (reopened ??= ledger.reopen(fresh, current));
      return deep ? answers.deep : answers.task;
    },
  };
}

type DeepTestRecovery<Attempt> =
  | Readonly<{ ready: true; tests: readonly Attempt[] }>
  | Readonly<{ ready: false }>;

// The recovered attempts are known only when the whole scan succeeded; a
// failure answers not ready and leaves the caller's attempts as they were.
export async function recoverDeepTests<Attempt>(
  recover: () => Promise<readonly Attempt[]>,
): Promise<DeepTestRecovery<Attempt>> {
  try {
    return { ready: true, tests: await recover() };
  } catch {
    return { ready: false };
  }
}

/** Publishes the recovered deep tests; a failed scan keeps the earlier ones. */
export function publishDeepTests<Attempt>(
  recovery: DeepTestRecovery<Attempt>,
  ports: Readonly<{
    setTests: (tests: readonly Attempt[]) => void;
    setReady: (ready: boolean) => void;
  }>,
): void {
  if (recovery.ready) ports.setTests(recovery.tests);
  ports.setReady(recovery.ready);
}
