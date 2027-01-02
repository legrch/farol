import { expect, it } from "vitest";
import type { Intent } from "../contract/intent";
import { taskActionFeedback } from "./feedback";

it.each([
  ["pending", null, "Pin: In progress…"],
  [
    "unknown",
    null,
    "Pin: Outcome unknown. The action may have taken effect. Review the retained result in Unresolved actions before continuing.",
  ],
  [
    "refused",
    "TASK_OPERATION_IN_PROGRESS",
    "Pin: Another action is still in progress. Wait for its result.",
  ],
  [
    "refused",
    "TASK_CANCEL_PAGE_CHANGED",
    "Pin: Not cancelled. The ChatGPT window no longer shows this task's turn. Use Stop in the ChatGPT window if something is still running there.",
  ],
  ["refused", "ANOTHER", "Pin: Could not be completed."],
  ["applied", null, "Pin: Confirmed."],
] as const)("says of a %s command with %s", (state, code, said) => {
  const result: Intent = { id: "pin:task-1", state, code };
  expect(taskActionFeedback("Pin", result)).toBe(said);
});
