import { describe, expect, it } from "vitest";
import {
  buildId,
  otherBuild,
  op,
  otherOp,
  confirmation,
  session,
  snapshot,
} from "../../../../../tests/renderer/adopt-fixture";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import type { ProductConfigurationEvidence } from "../../../../../src/pkg/product-settings/contract";
import { directChatPreviewReceipt } from "./adopt";

type Evidence<K extends string> = Extract<
  ProductConfigurationEvidence,
  { kind: K }
>;

describe("receipts", () => {
  const revision = 1;
  const accountEvidence: Evidence<"chatgpt.chat-account-preview"> = {
    kind: "chatgpt.chat-account-preview",
    operationId: op,
    sessionId: session,
    confirmationId: confirmation,
    state: "observed",
  };
  const inspect = {
    kind: "chatgpt.inspect-chat-account",
    operationId: op,
  } as const;
  const base = () => snapshot();

  describe("directChatPreviewReceipt", () => {
    const run = (
      overrides: {
        value?: ProductConfigurationEvidence | undefined;
        before?: WindowSnapshot;
        current?: WindowSnapshot;
        revision?: number | null;
      } = {},
    ) =>
      directChatPreviewReceipt(
        inspect,
        "i",
        "value" in overrides ? overrides.value : accountEvidence,
        overrides.before ?? base(),
        overrides.current ?? base(),
        "revision" in overrides ? (overrides.revision ?? null) : revision,
      );
    it("retains the preview under this intention, build and revision", () =>
      expect(run()).toEqual({
        change: {
          directChatPreview: {
            intention: "i",
            buildId,
            revision,
            value: accountEvidence,
          },
        },
      }));
    it.each([
      ["no revision", { revision: null }],
      ["another revision than the settings it came from", { revision: 9 }],
      ["no evidence", { value: undefined }],
      [
        "another operation's evidence",
        { value: { ...accountEvidence, operationId: otherOp } },
      ],
      [
        "another kind of evidence",
        { value: { kind: "chatgpt.deep-test-status", attempts: [] } as never },
      ],
      [
        "a window that is not ready",
        { before: snapshot({ configuration: null }) },
      ],
      ["a build that changed", { current: snapshot({ buildId: otherBuild }) }],
      [
        "a window that is not current",
        { current: snapshot({ status: "stale" }) },
      ],
      [
        "a preview already held",
        {
          current: snapshot({
            directChatPreview: {
              intention: "x",
              buildId,
              revision,
              value: accountEvidence,
            },
          }),
        },
      ],
      [
        "a conversation already open",
        {
          before: snapshot({
            readConversation: { operationId: op, buildId, revision, turns: [] },
          }),
        },
      ],
    ])("is unconfirmed for %s", (_label, overrides) =>
      expect(run(overrides)).toEqual({
        ends: { id: "i", state: "unknown", code: "CHAT_ACCOUNT_UNCONFIRMED" },
      }),
    );
  });
});
