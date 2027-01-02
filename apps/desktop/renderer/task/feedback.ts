// What the chat's sheet says one of its commands came to.
import type { Intent } from "../contract/intent";

export function taskActionFeedback(label: string, result: Intent) {
  if (result.state === "pending") return `${label}: In progress…`;
  if (result.state === "unknown")
    return `${label}: Outcome unknown. The action may have taken effect. Review the retained result in Unresolved actions before continuing.`;
  if (result.state === "refused") {
    if (result.code === "TASK_OPERATION_IN_PROGRESS")
      return `${label}: Another action is still in progress. Wait for its result.`;
    if (result.code === "TASK_CANCEL_PAGE_CHANGED")
      return `${label}: Not cancelled. The ChatGPT window no longer shows this task's turn. Use Stop in the ChatGPT window if something is still running there.`;
    return `${label}: Could not be completed.`;
  }
  return `${label}: Confirmed.`;
}
