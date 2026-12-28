import { describe, expect, it } from "vitest";
import { CodexTaskSelectionSchema } from "../../apps/desktop/ipc/configuration/contract.ts";

// Pure Settings values only; no provider membership or native proof.
const threadId = "0e4b2463-5506-47d5-a1a0-b4b84e941301";
const turnId = "turn-exact_1";
const saved = {
  transport: "codex-shared-proxy/v1",
  socketPath: "/fixture/codex.sock",
  expectedCodexHome: "/fixture/codex-home",
  workspaceId: "00000000-0000-4000-8000-000000000002",
  projectId: "00000000-0000-4000-8000-000000000003",
  projectRoot: "/fixture/project",
  projectIdentity: { device: "1", inode: "2" },
  gitCommonDirectory: "/fixture/project/.git",
  execution: { sandbox: "read-only", approvalPolicy: "on-request" },
  harness: "codex",
  computerGeneration: 1,
  hostGeneration: 1,
  approvedAt: "2026-10-04T10:00:00.000Z",
  expiresAt: Date.parse("2026-10-04T11:00:00.000Z"),
};

describe("Codex exact read selection Settings contract", () => {
  it.each([
    {},
    { observeThreadId: threadId },
    { observeThreadId: threadId, observeTurnId: turnId },
    { observeThreadId: threadId, observeTurnId: "a".repeat(120) },
  ])("reads a saved selection with %j", (reference) => {
    expect(CodexTaskSelectionSchema.parse({ ...saved, ...reference })).toEqual({
      ...saved,
      ...reference,
    });
  });

  it.each([
    { observeTurnId: turnId },
    { observeThreadId: undefined, observeTurnId: turnId },
    { observeThreadId: null, observeTurnId: turnId },
    { observeThreadId: "thread/path", observeTurnId: turnId },
    { observeThreadId: "not-a-thread", observeTurnId: turnId },
    ...[
      "",
      " ",
      "turn later",
      "turn/path",
      "turn.path",
      "turn:1",
      "turn\n",
      "turn\0",
      "t\u00fcrn",
      "a".repeat(121),
      null,
      1,
    ].map((observeTurnId) => ({ observeThreadId: threadId, observeTurnId })),
  ])("refuses a malformed or partial saved reference %j", (reference) => {
    expect(
      CodexTaskSelectionSchema.safeParse({ ...saved, ...reference }).success,
    ).toBe(false);
  });

  it("roundtrips exact IDs unchanged without normalizing or inventing proof", () => {
    const reference = { observeThreadId: threadId, observeTurnId: turnId };
    const stored = CodexTaskSelectionSchema.parse(
      JSON.parse(JSON.stringify({ ...saved, ...reference })),
    );
    expect(stored).toEqual({ ...saved, ...reference });
    for (const extra of [
      { latestTurn: true },
      { reference: { threadId, turnId } },
      { retained: true },
      { resultEvidence: "provider_history" },
    ]) {
      expect(
        CodexTaskSelectionSchema.safeParse({ ...saved, ...reference, ...extra })
          .success,
      ).toBe(false);
    }
  });
});
