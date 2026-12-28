// The receipts of the tests, each under its own attempt.
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";

// A test records each attempt under its own operation id, so the next attempt
// does not replace the last one. Other ids name the subject the action is on.
const separateAttempt = /^(connection-test:run|deep-test:run):/u;

const ownCustody =
  /^(?:deep-test:(?:status|run|ack)|connection-test:run):[0-9a-f-]{36}$/u;
/**
 * These commands retain their own original-attempt custody. Explicit
 * connection checks publish attachment only after Go verification through
 * the existing writer.
 */
export function keepsOwnAttempt(key: string): boolean {
  return ownCustody.test(key);
}

/** Whether a later attempt of the same action was applied after this one. */
export function refusalAnswered(
  intent: Intent,
  intents: WindowSnapshot["intents"],
): boolean {
  const action = separateAttempt.exec(intent.id)?.[1];
  if (!action) return false;
  const keys = Object.keys(intents);
  return keys.slice(keys.indexOf(intent.id) + 1).some((key) => {
    const later = intents[key]!;
    return (
      key.startsWith(`${action}:`) &&
      later.state === "applied" &&
      !later.cancelled
    );
  });
}
