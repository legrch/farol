import { describe, expect, it } from "vitest";
import { z } from "zod";
import { workspaceContinuitySchema } from "./continuity";

const schema = workspaceContinuitySchema(
  z.string().min(1),
  z.string().startsWith("/"),
  z.string().min(1),
  z.string().length(64),
);
const value = {
  schema: "farol.workspace-continuity/1",
  computerId: "computer",
  workspaceId: "workspace",
  root: "/project",
  filesystem: "apfs",
  volumeUuid: "465a9d2b-2080-4324-8d68-190efb462e01",
  fileId: "18446744073709551615",
  birthSeconds: "0",
  birthNanoseconds: "999999999",
  enrollment: {
    operationId: "operation",
    selectedAt: "now",
    policySha256: "a".repeat(64),
  },
};

describe("persisted workspace continuity", () => {
  it("keeps exact large counters", () => {
    expect(schema.parse(value)).toEqual(value);
  });

  it.each([
    { fileId: "0" },
    { fileId: "18446744073709551616" },
    { fileId: "01" },
    { birthSeconds: "-1" },
    { birthNanoseconds: "1000000000" },
    { volumeUuid: "00000000-0000-0000-0000-000000000000" },
    { filesystem: "hfs" },
  ])("refuses %o", (change) => {
    expect(schema.safeParse({ ...value, ...change }).success).toBe(false);
  });
});
