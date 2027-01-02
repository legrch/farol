import { expect, it } from "vitest";
import {
  OperationMetadataSchema,
  OperationEntrySchema,
  OperationLabelSchema,
  OperationTargetSchema,
} from "./row";

it("cleans and bounds untrusted owner text", () => {
  expect(OperationLabelSchema.parse("a\u0000b")).toBe("ab");
  expect(OperationLabelSchema.parse("x".repeat(161))).toHaveLength(160);
  expect(OperationLabelSchema.parse(7)).toBe("[unrepresentable]");
  expect(
    OperationTargetSchema.parse({ relativePath: "../secret", command: "rm" }),
  ).toEqual({ relativePath: "[unrepresentable]", command: "other" });
});

it("reads both connector sources with the same operation schema", () => {
  const row = {
    id: "00000000-0000-4000-8000-000000000001",
    at: 1,
    durationMs: 1,
    kind: "computer_workspace_list",
    target: {},
    outcome: "done",
    code: null,
  };
  for (const source of ["ChatGPT", "Claude"]) {
    expect(OperationEntrySchema.parse({ ...row, source })).toEqual({
      ...row,
      source,
    });
  }
  expect(
    OperationEntrySchema.safeParse({ ...row, source: "claude-local" }).success,
  ).toBe(false);
});

it("reads historical updater rows without admitting them as new operations", () => {
  const metadata = { source: "Updater", kind: "update.apply", target: {} };
  const row = {
    ...metadata,
    id: "00000000-0000-4000-8000-000000000001",
    at: 1,
    durationMs: 10,
    outcome: "unknown",
    code: "UPDATE_HANDOFF_UNKNOWN",
  };
  expect(OperationEntrySchema.parse(row)).toEqual(row);
  expect(OperationMetadataSchema.safeParse(metadata).success).toBe(false);
  expect(
    OperationMetadataSchema.safeParse({ ...metadata, source: "Setup" }).success,
  ).toBe(false);
  expect(
    OperationEntrySchema.safeParse({ ...row, code: "UPDATE_INVENTED" }).success,
  ).toBe(false);
});
