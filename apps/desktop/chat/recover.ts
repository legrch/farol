// ChatGPT state recovery at startup: the operation ledger's journals, which Go
// recovers once and before anything can send, and the retained conversation. Main keeps every owner; each step reports its
// outcome and no failure aborts startup, because each falls back to an empty
// state that the rest of the profile already handles. Nothing here retries.
//
import type { OperationRecord } from "../bridge/operation";
import type { OperationLedger } from "./ledger";

// Two steps publish through setter ports, not a returned value: between their
// awaits a Quit can run, and it must see exactly the assignments that had
// already happened, in the order they happened.

export type ChatGptTaskPorts<
  Task extends { readonly result?: Result | null | undefined },
  Result,
> = Readonly<{
  // What waits for delivery after the one recovery of this start; null for
  // nothing, and it throws where that was not answered.
  recover: () => Promise<Task | null>;
  recordObservation: (result: Result) => Promise<Readonly<{ ok: boolean }>>;
  setRecoverableTask: (task: Task | null) => void;
  setObservationPersisted: (persisted: boolean) => void;
}>;

// The ledger recovers its shared journal and a retained result is recorded as an
// observation. A failure anywhere clears both published values.
export async function recoverChatGptTask<
  Task extends { readonly result?: Result | null | undefined },
  Result,
>(ports: ChatGptTaskPorts<Task, Result>): Promise<void> {
  try {
    const task = await ports.recover();
    ports.setRecoverableTask(task);
    if (task?.result) {
      const recorded = await ports.recordObservation(task.result);
      ports.setObservationPersisted(recorded.ok);
    }
  } catch {
    ports.setRecoverableTask(null);
    ports.setObservationPersisted(false);
  }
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

export type DeepTestRecovery<Attempt> =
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

export type ChatGptConversationPorts<
  Store extends { load(): Promise<Conversation | null> },
  Conversation extends {
    readonly state: string;
    readonly conversationUrl: string | null;
  },
> = Readonly<{
  create: () => Store;
  canonicalUrl: (url: string) => string | null;
  setStore: (store: Store | null) => void;
  setConversation: (conversation: Conversation | null) => void;
}>;

// `retainedUrl` is the canonical address of a retained conversation, or null
// when the profile starts at its home. A retained record without an address,
// or whose address is not already canonical, is corrupt: the store and the
// conversation are cleared and the profile starts at home.
export async function recoverChatGptConversation<
  Store extends { load(): Promise<Conversation | null> },
  Conversation extends {
    readonly state: string;
    readonly conversationUrl: string | null;
  },
>(
  ports: ChatGptConversationPorts<Store, Conversation>,
): Promise<Readonly<{ retainedUrl: string | null }>> {
  try {
    const store = ports.create();
    ports.setStore(store);
    const conversation = await store.load();
    ports.setConversation(conversation);
    if (conversation?.state !== "retained") return { retainedUrl: null };
    const url = conversation.conversationUrl;
    if (url === null) throw new Error("CHATGPT_CONVERSATION_STATE_CORRUPT");
    const canonical = ports.canonicalUrl(url);
    if (canonical !== url)
      throw new Error("CHATGPT_CONVERSATION_STATE_CORRUPT");
    return { retainedUrl: canonical };
  } catch {
    ports.setStore(null);
    ports.setConversation(null);
    return { retainedUrl: null };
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
