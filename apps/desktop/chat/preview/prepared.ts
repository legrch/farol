import type { LedgerAnswer } from "../../engine/bridge/chat/operation.ts";
import type { PreparedTaskBridge } from "../../engine/bridge/chat/prepared.ts";
import type {
  ChatTaskCurrent,
  ChatTaskVerdict,
} from "../../engine/bridge/wire.ts";
import type { Cleanups } from "../../host/quit/cleanups";
import { ledgerFailure } from "./ledger";

// The prepared ChatGPT task is Go's: how long it lives and whether it is current.
// This is the desktop's side of the two questions the app asks of it. Quit waits
// for the removal of the copies an earlier run left. Nothing here is sent twice.

export type PreparedBridge = Pick<PreparedTaskBridge, "recover" | "current">;

type NotDone = Exclude<LedgerAnswer<never>, { status: "done" }>;

const FAILED = "CHATGPT_TASK_JOURNAL_FAILED";

// Go's own reasons; every other code is the ledger's.
const reasons = [
  "SETTINGS_UNAVAILABLE",
  "WORKSPACE_NOT_FOUND",
  "WORKSPACE_VERIFICATION_REQUIRED",
  "CHATGPT_CONNECTION_NOT_VERIFIED",
  "CHATGPT_TASK_REQUIRES_REVIEW",
  "CHATGPT_TASK_PREVIEW_PENDING",
  "CHATGPT_TASK_PREVIEW_NOT_FOUND",
  "CHATGPT_TASK_PREVIEW_EXPIRED",
  "CHATGPT_ATTACHMENT_PREVIEW_PENDING",
  "CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND",
  "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED",
  "CHATGPT_ATTACHMENT_TYPE_UNSUPPORTED",
  "CHATGPT_ATTACHMENT_TOO_LARGE",
  "CHATGPT_ATTACHMENT_REFERENCE_MISSING",
  "CHATGPT_ATTACHMENT_SELECTION_INVALID",
  "CHATGPT_ATTACHMENT_STAGING_FAILED",
] as const;

/** What the owner is told of a verdict's code. */
export function taskReason(code: string) {
  return reasons.find((reason) => reason === code) ?? FAILED;
}

// What Go's owner of the read-only task answers beside those, and why the
// publication its preview needs is refused.
const readonlyReasons = [
  ...reasons,
  "AUTHORITY_CHANGE_IN_PROGRESS",
  "CHATGPT_ACCOUNT_CONFIRMATION_INVALID",
  "CHATGPT_CONVERSATION_BUSY",
  "CHATGPT_CONVERSATION_REFUSED",
  "CHATGPT_PROMPT_TOO_LARGE",
  "CHATGPT_TASK_IN_PROGRESS",
  "CONNECTOR_STOP_REQUIRED",
] as const;

/** What the owner is told of a code of the read-only task; null for others. */
export function readonlyReason(code: string) {
  return readonlyReasons.find((reason) => reason === code) ?? null;
}

/** What the owner is told of a call that was not done. */
export function taskFailure(answer: NotDone) {
  const reason = reasons.find((held) => held === answer.code);
  return answer.status === "refused" && reason ? reason : ledgerFailure(answer);
}

export type PreparedTasks = Readonly<{
  /**
   * Once for each engine, at the start and after it was replaced: the copies an
   * earlier one left are removed, those of its previews too.
   */
  recover(): Promise<void>;
  current(query: ChatTaskCurrent): Promise<LedgerAnswer<ChatTaskVerdict>>;
}>;

export function createPreparedTasks(
  bridge: () => PreparedBridge | null,
  cleanups: Cleanups,
  // The preview on screen, of either kind. Go gives up a held one, not sent,
  // that differs: its cancel never arrived.
  shown: () => string | undefined = () => undefined,
): PreparedTasks {
  const none = { status: "refused", code: FAILED } as const;
  const unknown = { status: "unknown", code: FAILED } as const;

  async function asked<T>(
    send: (go: PreparedBridge) => Promise<LedgerAnswer<T>>,
  ): Promise<LedgerAnswer<T>> {
    const go = bridge();
    // The bridge classifies its own failures; anything else may have been sent.
    return go ? send(go).catch(() => unknown) : none;
  }

  return {
    recover: async () => {
      if (!bridge()) return;
      // Go keeps what a failed clean-up means, that no further file is taken
      // in; Quit reports it.
      await cleanups
        .track(async () => {
          const answer = await asked((go) => go.recover());
          if (answer.status !== "done") throw new Error(FAILED);
        })
        .catch(() => undefined);
    },
    // The question writes nothing, so a lost answer is no unconfirmed outcome.
    current: async (query) => {
      const shownId = shown();
      const answer = await asked((go) =>
        go.current(shownId === undefined ? query : { ...query, shownId }),
      );
      return answer.status === "done" ? answer : none;
    },
  };
}
