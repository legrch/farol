import { expect, it } from "vitest";
import { RetiredReplyQuerySchema, RetiredReplyResponseSchema } from "./replies";

const context = { profileId: "profile", backendGeneration: "backend" };

it("admits only the two stored-copy reads", () => {
  expect(
    RetiredReplyQuerySchema.safeParse({ kind: "archive-list", after: "" })
      .success,
  ).toBe(true);
  expect(
    RetiredReplyQuerySchema.safeParse({
      kind: "list",
      workspaceId: "465a9d2b-2080-4324-8d68-190efb462e01",
      relativePath: "a",
    }).success,
  ).toBe(false);
});

it("never carries a folder observation back", () => {
  const parse = (result: unknown) =>
    RetiredReplyResponseSchema.safeParse({ context, result }).success;
  expect(parse({ status: "unknown" })).toBe(true);
  expect(
    parse({
      status: "ok",
      data: {
        kind: "list",
        relativePath: "a",
        entries: [],
        truncated: false,
      },
    }),
  ).toBe(false);
});
