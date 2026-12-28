// Which reply proves a check, and what its intent then says of it.
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Change } from "../../kit/change";
import { unknown } from "../../kit/intent";
import type { Begin, Command } from "../../kit/steps";

/** The unknown intent for a deep test whose conversation is unconfirmed. */
export function deepTestUnconfirmedPatch(
  state: WindowSnapshot,
  operationId: string,
): Change | null {
  const key = `deep-test:run:${operationId}`;
  const current = state.intents[key];
  if (current && current.state !== "pending" && current.state !== "unknown")
    return null;
  return {
    intents: {
      ...state.intents,
      [key]: {
        id: key,
        state: "unknown",
        code: "CHATGPT_CONVERSATION_UNCONFIRMED",
      },
    },
  };
}

export const runDeepTest: Begin<Command<"chatgpt.run-deep-test">> = (
  command,
  intention,
) => ({
  // Success without the matching proof is unknown, never applied.
  confirm: ({ outcome, evidence }) =>
    outcome.result.ok &&
    (evidence?.kind !== "chatgpt.deep-test-result" ||
      evidence.operationId !== command.operationId)
      ? unknown(intention, "CHATGPT_CONVERSATION_UNCONFIRMED")
      : null,
  carries: (evidence) =>
    evidence.kind === "chatgpt.deep-test-result"
      ? { deepTestRetained: true }
      : {},
});

export const testConnection: Begin<Command<"connector.test-connection">> = (
  command,
  intention,
) => ({
  confirm: ({ outcome, evidence }) =>
    outcome.result.ok &&
    (evidence?.kind !== "connector.connection-check" ||
      evidence.operationId !== command.operationId)
      ? unknown(intention, "CONNECTION_CHECK_UNCONFIRMED")
      : null,
  carries: (evidence): Partial<Intent> =>
    evidence.kind === "connector.connection-check" && evidence.steps
      ? { connectionCheck: { steps: evidence.steps } }
      : {},
});

/** The unread result of an earlier task, which clearing it acknowledges. */
export const recoverTask: Begin<
  Command<"chatgpt.recover-task-result">
> = () => ({
  carries: (evidence) =>
    evidence.kind === "chatgpt.task-recovery"
      ? { retainedTask: evidence.operationId }
      : {},
});
