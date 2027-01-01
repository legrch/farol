// The receipts of a read-only task: its preview, the account step it earns, and
// the cancellation that retires it.
import type { WindowSnapshot } from "../../contract/snapshot";
import { outcomeUnknown, unknown } from "../../kit/intent";
import type { Answer, Begin, Command, Step } from "../../kit/steps";

/** The read-only task preview a `chatgpt.prepare-readonly-task` earns. */
export function readPreviewReceipt(
  command: Command<"chatgpt.prepare-readonly-task">,
  intention: string,
  value: Answer["evidence"],
  retained: WindowSnapshot["readPreview"],
  before: WindowSnapshot,
  current: WindowSnapshot,
  revision: number | null,
): Step {
  if (
    revision === null ||
    before.configuration?.status !== "ready" ||
    revision !== before.configuration.settings.revision ||
    !before.buildId ||
    before.buildId !== current.buildId ||
    value?.kind !== "chatgpt.readonly-task-preview" ||
    value.workspaceId !== command.workspaceId ||
    value.account !== undefined ||
    retained !== null
  )
    return { ends: unknown(intention, "READ_PREVIEW_UNCONFIRMED") };
  return {
    change: {
      readPreview: {
        engineRestarts: before.engineRestarts ?? 0,
        prepareIntention: intention,
        evidenceIntention: intention,
        buildId: before.buildId,
        revision,
        value,
      },
    },
  };
}

/** The account step a read-only preview earns from inspect or approve. */
export function readAccountReceipt(
  command: Command<
    "chatgpt.inspect-readonly-account" | "chatgpt.approve-readonly-account"
  >,
  intention: string,
  value: Answer["evidence"],
  retained: WindowSnapshot["readPreview"],
  before: WindowSnapshot,
  current: WindowSnapshot,
  revision: number | null,
): Step {
  const sameMetadata =
    retained &&
    value?.kind === "chatgpt.readonly-task-preview" &&
    JSON.stringify({ ...retained.value, account: undefined }) ===
      JSON.stringify({ ...value, account: undefined });
  if (
    !retained ||
    before.readPreview !== retained ||
    retained.value.operationId !== command.operationId ||
    retained.buildId !== current.buildId ||
    revision !== retained.revision ||
    !sameMetadata ||
    value?.kind !== "chatgpt.readonly-task-preview" ||
    !value.account ||
    (retained.value.account &&
      retained.value.account.confirmationId !== value.account.confirmationId) ||
    (retained.value.account?.state === "approved" &&
      value.account.state !== "approved") ||
    (command.kind === "chatgpt.inspect-readonly-account" &&
      value.account.state !== "observed") ||
    (command.kind === "chatgpt.approve-readonly-account" &&
      (!retained.value.account ||
        retained.value.account.confirmationId !== command.confirmationId ||
        value.account.confirmationId !== command.confirmationId ||
        value.account.state !== "approved"))
  )
    return { ends: unknown(intention, "READ_ACCOUNT_UNCONFIRMED") };
  return {
    change: {
      readPreview: { ...retained, evidenceIntention: intention, value },
    },
  };
}

export const prepareTask: Begin<Command<"chatgpt.prepare-readonly-task">> = (
  command,
  intention,
) => ({
  adopt: ({ evidence, before, now, revision }) =>
    readPreviewReceipt(
      command,
      intention,
      evidence,
      now.readPreview,
      before,
      now,
      revision,
    ),
});

export const accountStep: Begin<
  Command<
    "chatgpt.inspect-readonly-account" | "chatgpt.approve-readonly-account"
  >
> = (command, intention) => ({
  adopt: ({ evidence, before, now, revision }) =>
    readAccountReceipt(
      command,
      intention,
      evidence,
      now.readPreview,
      before,
      now,
      revision,
    ),
});

export const cancelTask: Begin<Command<"chatgpt.cancel-readonly-task">> = (
  command,
  intention,
  asked,
) => {
  const exact = asked.readPreview;
  const matches = ({ before, now }: Answer) =>
    exact?.value.operationId === command.operationId &&
    before.readPreview === exact &&
    now.readPreview === exact;
  return {
    confirm: (answer) => {
      const { result } = answer.outcome;
      if (!matches(answer)) return outcomeUnknown(intention);
      const answered = result.ok
        ? result.discarded
        : result.discard?.operationId;
      return answered === command.operationId
        ? null
        : outcomeUnknown(intention);
    },
    // An older success still retires its own receipt after a newer refresh.
    adopt: (answer) =>
      matches(answer) ? { change: { readPreview: null } } : null,
    settle: (answer, intent) => {
      const { result } = answer.outcome;
      if (result.ok) return null;
      if (
        !matches(answer) ||
        result.discard?.operationId !== command.operationId
      )
        return { ends: outcomeUnknown(intention) };
      return { ends: { ...intent, discard: result.discard } };
    },
  };
};
