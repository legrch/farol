import { expect, it, vi } from "vitest";
import { BridgeError } from "../../bridge/client.ts";
import { benchCall } from "../../../../tests/fixtures/mcp-tools.ts";
import {
  explainedReadOnly,
  judged,
  readOnlyRefusal,
  refused,
  thrown,
  unknownOutcome,
  type Refuse,
} from "./refusal.ts";

const failure: Refuse = (status, code) =>
  refused(
    "computer_workspace_write",
    benchCall,
    "op",
    undefined,
    status,
    code,
    false,
  );
const state = {
  cut: false,
  signal: new AbortController().signal,
  finalStopping: false,
  dispatched: true,
  changes: true,
  lifecycle: undefined,
};

it("keeps a classified throw and leaves any other one unknown after dispatch", () => {
  expect(
    thrown(new BridgeError("refused", "SOME_CODE"), true, failure),
  ).toMatchObject({
    structuredContent: { status: "refused", code: "SOME_CODE" },
  });
  expect(thrown(new Error("private"), true, failure)).toMatchObject({
    structuredContent: {
      status: "unknown",
      code: "computer_mcp_handler_failed",
      retry: "never",
    },
  });
  expect(thrown(new Error("private"), false, failure)).toMatchObject({
    structuredContent: { status: "refused" },
  });
});

it("makes a dispatched answer unknown after a Stop, except Go's own refusal", () => {
  const answered = failure("refused", "OTHER");
  const stopped = { ...state, finalStopping: true };
  expect(judged(answered, state, failure)).toBe(answered);
  const after = judged(answered, stopped, failure);
  expect(unknownOutcome(after)).toBe(true);
  const engine = failure("refused", "COMPUTER_MCP_STOPPING");
  expect(judged(engine, stopped, failure)).toBe(engine);
});

it("names a Read only workspace as its owner does", () => {
  const onEffectUnknown = vi.fn();
  const answer = {
    content: [],
    structuredContent: {
      status: "refused",
      refusalReason: "workspace_read_only",
    },
  };
  const refusal = readOnlyRefusal(answer)!;
  expect(
    explainedReadOnly(
      { workspaceLabel: () => "brain", onEffectUnknown },
      refusal,
      {
        source: "ChatGPT",
        kind: "computer_workspace_remove",
        target: { workspace: "workspace" },
      },
      false,
    ).structuredContent,
  ).toMatchObject({
    message: expect.stringContaining(
      "This call removed nothing. Workspace brain is Read only.",
    ),
  });
  expect(readOnlyRefusal(failure("refused", "OTHER"))).toBeUndefined();
});
