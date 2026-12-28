import { describe, expect, it } from "vitest";
import {
  buildId,
  otherBuild,
  op,
  otherOp,
  confirmation,
  session,
  workspaceId,
  snapshot,
  answeredResult,
  answer,
} from "../../../../../tests/renderer/adopt-fixture";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import type { ReadConversationView } from "../../../../../src/pkg/product-settings/conversation";
import { converse, readConversationAdoption } from "./adopt";

describe("read conversation adoption", () => {
  const view = {
    kind: "chatgpt.readonly-conversation",
    operationId: op,
    handleId: "h",
  } as unknown as ReadConversationView;
  const revision = 1;
  const inspection = {
    intention: "inspect",
    buildId,
    revision,
    value: {
      kind: "chatgpt.chat-account-preview",
      operationId: op,
      sessionId: session,
      confirmationId: confirmation,
      state: "observed",
    },
  } satisfies NonNullable<WindowSnapshot["directChatPreview"]>;
  const preview = {
    prepareIntention: "p",
    evidenceIntention: "p",
    buildId,
    revision,
    value: {
      kind: "chatgpt.readonly-task-preview",
      operationId: op,
      workspaceId,
      workspaceLabel: "w",
      relativePath: "a.txt",
      bytes: 1,
      contextCharacters: 1,
      contextLimit: 24_000,
      contextTruncated: false,
      excludedPaths: [],
      expiresAt: "2026-10-04T20:05:00.000Z",
      account: { confirmationId: confirmation, state: "approved" },
    },
  } satisfies NonNullable<WindowSnapshot["readPreview"]>;

  const submit = {
    kind: "chatgpt.submit-readonly-task",
    operationId: op,
    attemptId: "00000000-0000-4000-8000-0000000000aa",
  } as const;
  const typed = {
    kind: "chatgpt.start-conversation",
    operationId: op,
    confirmationId: confirmation,
    prompt: "hi",
  } as const;
  const observe = {
    kind: "chatgpt.observe-readonly-conversation",
    operationId: op,
    handleId: "h",
    cursor: "1",
  } as const;
  const ack = {
    kind: "chatgpt.ack-readonly-conversation",
    operationId: op,
    handleId: "h",
    resultId: "r",
    cursor: "2",
  } as const;
  const follow = {
    kind: "chatgpt.follow-readonly-conversation",
    operationId: op,
    handleId: "h",
    prompt: "more",
  } as const;
  const asConversation = (value: unknown) =>
    value as Parameters<typeof readConversationAdoption>[1];

  it.each([
    ["a submitted start", submit, "start", { readPreview: preview }, {}],
    [
      "a typed start",
      typed,
      "typed-start",
      { directChatPreview: inspection },
      { sessionId: session },
    ],
    ["progress", observe, "progress", {}, { handleId: "h", cursor: "1" }],
    [
      "an acknowledgement",
      ack,
      "ack",
      {},
      { handleId: "h", resultId: "r", cursor: "2" },
    ],
    ["a follow", follow, "follow", {}, { handleId: "h" }],
  ] as const)("plans %s", (_label, command, action, held, extra) => {
    const before = snapshot(held);
    const plan = readConversationAdoption(
      command,
      asConversation(view),
      before,
      snapshot(held),
      revision,
    );
    expect(plan).toEqual({
      view,
      input: { action, operationId: op, buildId, revision, ...extra },
    });
  });

  const withStart = snapshot({ readPreview: preview });
  const withTyped = snapshot({ directChatPreview: inspection });
  it.each([
    [
      "the reply is not a conversation",
      submit,
      withStart,
      withStart,
      revision,
      { kind: "chatgpt.readonly-task-preview" },
    ],
    ["there is no value", submit, withStart, withStart, revision, undefined],
    [
      "the window is stale",
      submit,
      withStart,
      snapshot({ readPreview: preview, status: "stale" }),
      revision,
      view,
    ],
    [
      "the build changed",
      submit,
      withStart,
      snapshot({ readPreview: preview, buildId: otherBuild }),
      revision,
      view,
    ],
    ["there is no revision", submit, withStart, withStart, null, view],
    [
      "a start finds no preview",
      submit,
      snapshot(),
      snapshot(),
      revision,
      view,
    ],
    [
      "a start's preview was replaced",
      submit,
      withStart,
      snapshot({ readPreview: { ...preview } }),
      revision,
      view,
    ],
    [
      "a start's preview is not approved",
      submit,
      snapshot({
        readPreview: {
          ...preview,
          value: {
            ...preview.value,
            account: { confirmationId: confirmation, state: "observed" },
          },
        },
      }),
      withStart,
      revision,
      view,
    ],
    [
      "a start's preview belongs to another operation",
      { ...submit, operationId: otherOp },
      withStart,
      withStart,
      revision,
      view,
    ],
    [
      "a start's preview belongs to another revision",
      submit,
      withStart,
      withStart,
      revision + 1,
      view,
    ],
    [
      "a typed start finds no inspection",
      typed,
      snapshot(),
      snapshot(),
      revision,
      view,
    ],
    [
      "a typed start was confirmed differently",
      { ...typed, confirmationId: otherOp },
      withTyped,
      withTyped,
      revision,
      view,
    ],
    [
      "a typed start's inspection was replaced",
      typed,
      withTyped,
      snapshot({ directChatPreview: { ...inspection } }),
      revision,
      view,
    ],
  ] as const)(
    "plans nothing when %s",
    (_label, command, before, current, rev, value) =>
      expect(
        readConversationAdoption(
          command,
          asConversation(value),
          before,
          current,
          rev,
        ),
      ).toBeNull(),
  );

  it("plans nothing when the retained conversation moved during the call", () => {
    const retained = {
      operationId: op,
      buildId,
      revision,
      turns: [],
    } as WindowSnapshot["readConversation"];
    expect(
      readConversationAdoption(
        observe,
        asConversation(view),
        snapshot(),
        snapshot({ readConversation: retained }),
        revision,
      ),
    ).toBeNull();
  });
});

it("calls a reply that carries no conversation unknown", () => {
  const command = {
    kind: "chatgpt.ack-readonly-conversation",
    operationId: op,
    handleId: "h",
    resultId: "r",
    cursor: "2",
  } as const;
  const steps = converse(command, "i", snapshot());
  expect(steps.adopt?.(answer(answeredResult({}), { revision: null }))).toEqual(
    {
      ends: {
        id: "i",
        state: "unknown",
        code: "READ_CONVERSATION_UNCONFIRMED",
      },
    },
  );
});
