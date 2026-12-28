import type { Refusals } from "../../kit/ask";

export const refusals = {
  unavailable: "CHAT_HISTORY_UNAVAILABLE",
  stale: "CHAT_HISTORY_STALE",
  crossed: "CHAT_HISTORY_CROSSED",
} as const satisfies Refusals;
