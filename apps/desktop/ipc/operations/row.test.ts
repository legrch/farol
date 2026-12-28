import { expect, it } from "vitest";
import { OperationLabelSchema, OperationTargetSchema } from "./row";

it("cleans and bounds untrusted owner text", () => {
  expect(OperationLabelSchema.parse("a\u0000b")).toBe("ab");
  expect(OperationLabelSchema.parse("x".repeat(161))).toHaveLength(160);
  expect(OperationLabelSchema.parse(7)).toBe("[unrepresentable]");
  expect(
    OperationTargetSchema.parse({ relativePath: "../secret", command: "rm" }),
  ).toEqual({ relativePath: "[unrepresentable]", command: "other" });
});
