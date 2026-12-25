import { expect, it } from "vitest";
import { agentOwesResult } from "./agent";
import type { ProductTaskAgent } from "./product-task";

const agent = (
  phase: ProductTaskAgent["phase"],
  parentDelivery: ProductTaskAgent["parentDelivery"] = "not_applicable",
): ProductTaskAgent => ({
  phase,
  workspaceId: "00000000-0000-4000-8000-000000000001",
  parentDelivery,
  workspaceEnforcement: "not_applicable",
  resultAvailable: false,
});

it.each([
  ["a running Agent", agent("running"), true],
  ["a finished one nobody took from", agent("completed", "pending"), true],
  ["a finished one that says no more", agent("completed"), true],
  ["one whose result was taken", agent("completed", "acknowledged"), false],
  ["a cancelled one", agent("cancelled"), false],
  ["one with an unknown outcome", agent("outcome_unknown"), false],
  ["no Agent", null, false],
  ["a task that never had one", undefined, false],
])("%s owes a result or not", (_name, given, owes) => {
  expect(agentOwesResult(given)).toBe(owes);
});
