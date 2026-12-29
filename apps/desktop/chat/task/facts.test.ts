import { createHash } from "node:crypto";
import { describe, expect, it } from "vitest";
import { taskFacts } from "./facts";

const account = { buildId: "build", profile: "p", runtimeGeneration: "g" };

function snapshot(
  chatgpt: Record<string, unknown> = {},
  computer: Record<string, unknown> = {},
  checked: unknown = null,
) {
  return {
    status: "ready",
    settings: {
      setup: { chatgpt, computer: { verified: checked } },
      computer: { generation: 3, workspaces: [], ...computer },
    },
  } as never;
}

describe("the facts of a prepared task", () => {
  it.each([
    ["no settings were read", undefined],
    ["the settings could not be read", { status: "error" } as never],
  ])("says only the build when %s", (_name, held) => {
    expect(taskFacts(held, "build")).toEqual({ buildId: "build" });
  });

  it("says nothing of an account or of a check that was not made", () => {
    expect(taskFacts(snapshot(), "build")).toEqual({
      buildId: "build",
      settings: {
        reviewRequired: false,
        computerGeneration: "3",
        workspaces: [],
      },
    });
  });

  it("says the verified account by the digest of its whole record", () => {
    const facts = taskFacts(
      snapshot(
        { verified: account, outcomeUnknown: true },
        {
          workspaces: [
            { workspaceId: "w1", rootIdentity: { dev: 1 } },
            { workspaceId: "w2" },
          ],
        },
        { workspaceId: "w1", configRevision: 3 },
      ),
      "build",
    );
    expect(facts.settings).toEqual({
      reviewRequired: true,
      account: createHash("sha256")
        .update('{"buildId":"build","profile":"p","runtimeGeneration":"g"}')
        .digest("hex"),
      accountBuildId: "build",
      computerGeneration: "3",
      verifiedWorkspaceId: "w1",
      verifiedGeneration: "3",
      workspaces: [
        { workspaceId: "w1", identified: true },
        { workspaceId: "w2", identified: false },
      ],
    });
  });

  it("keeps the digest whatever the key order, and changes it with any value", () => {
    const digest = (verified: unknown) =>
      taskFacts(snapshot({ verified }), "build").settings!.account;
    expect(digest({ a: 1, b: [2, { d: 3, c: undefined }] })).toBe(
      digest({ b: [2, { d: 3 }], a: 1 }),
    );
    expect(digest(account)).not.toBe(
      digest({ ...account, runtimeGeneration: "h" }),
    );
  });

  it("verifies no workspace from a check that named none", () => {
    expect(
      taskFacts(
        snapshot({}, {}, { workspaceId: null, configRevision: 3 }),
        "build",
      ).settings,
    ).not.toHaveProperty("verifiedGeneration");
  });
});
