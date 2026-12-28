import type { Refusals } from "../../kit/ask";

export const refusals = {
  unavailable: "RETIRED_REPLY_UNAVAILABLE",
  stale: "RETIRED_REPLY_STALE",
  crossed: "RETIRED_REPLY_CROSSED",
} as const satisfies Refusals;
