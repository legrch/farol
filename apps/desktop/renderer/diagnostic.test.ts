import { describe, expect, it } from "vitest";
import { SelfTestResponseSchema, SelfTestSelectionSchema } from "./diagnostic";

const selection = {
  operationId: "465a9d2b-2080-4324-8d68-190efb462e01",
  workspaceId: "workspace",
  computerGeneration: "1",
  planVersion: "1",
};
const report = {
  operationId: selection.operationId,
  workspaceId: "workspace",
  computerGeneration: "1",
  status: "partial",
  steps: [],
};
const observed = (change: object) =>
  SelfTestResponseSchema.safeParse({
    ok: true,
    kind: "observe",
    observation: {
      selection,
      state: "observed",
      report: { ...report, ...change },
    },
  }).success;

describe("self-test replies", () => {
  it("accepts a report of the selected run, with plan 1 implied", () => {
    expect(observed({})).toBe(true);
  });

  it.each([
    { operationId: "565a9d2b-2080-4324-8d68-190efb462e01" },
    { workspaceId: "other" },
    { computerGeneration: "2" },
    { planVersion: "2" },
    { status: "pass" },
  ])("refuses a report with %o", (change) => {
    expect(observed(change)).toBe(false);
  });

  it("keeps the generation inside exact integers", () => {
    const parse = (computerGeneration: string) =>
      SelfTestSelectionSchema.safeParse({ ...selection, computerGeneration })
        .success;
    expect(parse("9007199254740991")).toBe(true);
    expect(parse("9007199254740992")).toBe(false);
    expect(parse("01")).toBe(false);
  });
});
