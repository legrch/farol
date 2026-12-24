import type { LedgerAnswer } from "../bridge/operation.ts";
import type { PreparedTaskBridge, TaskFinished } from "../bridge/prepared.ts";
import type {
  ChatTaskFacts,
  ChatTaskFinish,
  ChatTaskPrepare,
  ChatTaskPrepared,
  ChatTaskSubmitted,
  ChatTaskVerdict,
  ChatTaskCurrent,
  ChatTaskCancelled,
} from "../bridge/wire.ts";
import type { Cleanups } from "../host/cleanups";
import { ledgerFailure, type OperationLedger } from "./ledger";

// The prepared ChatGPT task is Go's: whether a preview may be made, how long it
// lives, whether it is current and whether it may be sent. This is the desktop's
// side: the calls that write the ledger are counted with it, a preview taken or
// a permit answered after Quit claimed is not used, and Quit waits for every
// removal of copies. Nothing here is sent twice.

export type PreparedBridge = Pick<
  PreparedTaskBridge,
  "recover" | "current" | "prepare" | "submit" | "finish" | "cancel"
>;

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
  prepare(command: ChatTaskPrepare): Promise<LedgerAnswer<ChatTaskPrepared>>;
  /**
   * Only a done, granted answer permits the one Send. `saved`: the saved
   * conversation is still the one the preview was made beside.
   */
  submit(
    operationId: string,
    facts: ChatTaskFacts,
    saved: boolean,
  ): Promise<LedgerAnswer<ChatTaskSubmitted>>;
  /** What the page left of the permitted Send. Sent once, whatever came of it. */
  finish(command: ChatTaskFinish): Promise<TaskFinished>;
  /** `keepRecord` leaves the ledger's record to the next start. */
  cancel(
    operationId: string,
    keepRecord: boolean,
  ): Promise<LedgerAnswer<ChatTaskCancelled>>;
  /** Cancels for Quit: a copy that stayed is what its closer reports. */
  drop(operationId: string): void;
}>;

export function createPreparedTasks(
  bridge: () => PreparedBridge | null,
  ledger: Pick<OperationLedger, "owed" | "kept" | "open">,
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

  const naming = <T extends object>(body: T) => {
    const shownId = shown();
    return shownId === undefined ? body : { ...body, shownId };
  };

  // A copy that stayed is what Quit reports.
  const stayed = () =>
    void cleanups
      .track(() => Promise.reject(new Error(FAILED)))
      .catch(() => undefined);

  // The removal of copies is tracked until it is answered; one that is not
  // confirmed is what Quit reports. A record that was not discarded is the
  // call's own failure, and reports no clean-up: the next start discards it.
  function cancel(
    operationId: string,
    keepRecord: boolean,
  ): Promise<LedgerAnswer<ChatTaskCancelled>> {
    let answer: LedgerAnswer<ChatTaskCancelled> = unknown;
    return cleanups
      .track(async () => {
        let removed = false;
        const send = async (
          keep: boolean,
        ): Promise<LedgerAnswer<ChatTaskCancelled>> => {
          const got = await asked((go) => go.cancel(operationId, keep));
          if (got.status !== "done") return got;
          removed = got.value.removed;
          const { discard, code = FAILED } = got.value;
          return discard ? { status: discard, code } : got;
        };
        if (keepRecord) answer = await send(true);
        else {
          let taken = false;
          answer = await ledger.owed(() => {
            taken = true;
            return send(false);
          });
          // The ledger takes no more: the copies are still asked away, and
          // the record is left to the next start.
          if (!taken) answer = await send(true);
        }
        if (!removed) throw new Error(FAILED);
      })
      .then(
        () => answer,
        () => answer,
      );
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
      const answer = await asked((go) => go.current(naming(query)));
      return answer.status === "done" ? answer : none;
    },
    prepare: async (command) => {
      if (!ledger.open()) return none;
      const send = () => asked((go) => go.prepare(naming(command)));
      // Only an attachment task writes a record.
      const answer = await (command.kind === "attachment"
        ? ledger.owed(send)
        : send());
      // Quit claimed meanwhile: the record may be stored, and no preview of it
      // is to be kept.
      return answer.status === "done" && !ledger.open() ? unknown : answer;
    },
    submit: async (operationId, facts, saved) => {
      if (!ledger.open()) return none;
      let answer = none as LedgerAnswer<ChatTaskSubmitted>;
      await ledger.owed<unknown>(async () => {
        answer = await asked((go) => go.submit({ operationId, facts, saved }));
        const dropped = answer.status === "done" ? answer.value.dropped : null;
        // Of a preview that was given up its copies are Quit's to report, and
        // its record is the ledger's.
        if (dropped && !dropped.removed) stayed();
        return dropped?.discard
          ? { status: dropped.discard, code: FAILED }
          : answer;
      });
      return answer.status === "done" && answer.value.granted && !ledger.open()
        ? unknown
        : answer;
    },
    finish: async (command) => {
      let finished: TaskFinished = {
        removed: false,
        saved: command.page ? none : null,
        record: none,
      };
      let sent = false;
      await cleanups
        .track(async () => {
          await ledger.kept(async () => {
            sent = true;
            const answer = await asked((go) => go.finish(command));
            finished =
              answer.status === "done"
                ? answer.value
                : {
                    removed: false,
                    saved: command.page ? answer : null,
                    record: answer,
                  };
            return finished.record;
          });
          // The ledger takes no more: the copies are still asked away.
          if (!sent) {
            const got = await asked((go) =>
              go.cancel(command.operationId, true),
            );
            finished = {
              ...finished,
              removed: got.status === "done" && got.value.removed,
            };
          }
          if (!finished.removed) throw new Error(FAILED);
        })
        .catch(() => undefined);
      return finished;
    },
    cancel,
    drop: (operationId) => void cancel(operationId, true),
  };
}
