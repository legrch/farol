import { describe, expect, it, vi } from "vitest";
import type { Client } from "../client.ts";
import { BridgeError, RequestNotSentError } from "../errors.ts";
import { ReadonlyTaskBridge } from "./readonly.ts";
import type { ChatReadonlySubmit, ChatStarted, Json } from "../wire.ts";

// The calls and their classification only; the owner is tested in Go.
const operationId = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90";
const key = "c".repeat(64);
const context = { profileId: "profile", backendGeneration: "backend" };
const selection = {
  provider: "farol",
  alias: "chatgpt",
  accountId: key,
  modelId: "model",
  effort: "low",
  mode: "",
  toolsEnabled: false,
  connectorId: "",
  connectorGrantId: "",
};
const started: ChatStarted = {
  handle: {
    handleId: "handle",
    binding: {
      ...context,
      ownerId: "owner",
      sessionId: "session",
      taskId: operationId,
      taskEpoch: "1",
      participantId: "participant",
      turnId: "turn",
      operationId: "admission",
      turnGeneration: "1",
    },
  },
  selection,
  resolution: {
    requestedAlias: "chatgpt",
    requestedExecutor: "browser",
    requestedEffort: "",
    requestedMode: "",
    resolved: selection,
    configSHA256: "a".repeat(64),
    translationId: "id",
  },
  required: { model: true, effort: true, mode: false, connector: false },
};
const submission: ChatReadonlySubmit = {
  operationId,
  facts: { buildId: "build" },
  saved: true,
  confirmed: true,
  policy: {
    defaultHarness: "browser",
    harnesses: [
      {
        name: "browser",
        defaultModel: "chatgpt",
        models: [{ alias: "chatgpt", model: "model" }],
      },
    ],
  },
  profiles: [],
  requested: {},
};

function fixture(data: unknown, fault?: Error) {
  const request = vi.fn<Client["request"]>(async (_method, _body, options) => {
    if (fault) throw fault;
    return {
      status: "ok",
      requestId: options!.id!,
      operationId: options!.operationId!,
      context,
      data: data as Json,
    };
  });
  return {
    request,
    bridge: new ReadonlyTaskBridge({ request, verifiedContext: context }),
  };
}

const calls = (bridge: ReadonlyTaskBridge) => ({
  prepare: () =>
    bridge.prepare({
      operationId,
      sessionId: "session",
      turnId: "turn",
      workspaceId: "workspace",
      workspaceLabel: "Work",
      relativePath: "note.md",
      publication: {
        fence: "1",
        storeRevision: "1",
        settingsRevision: "1",
        generation: "1",
        approvalDigest: "a".repeat(64),
        publishOperationId: "publish",
      },
      facts: { buildId: "build" },
    }),
  approve: () =>
    bridge.approve({
      operationId,
      confirmedPrincipalKey: key,
      observation: {
        state: "observed",
        source: "provider-session-v1",
        principalKey: key,
        observedAtMillis: "1",
        expiresAtMillis: "2",
      },
    }),
  discard: () => bridge.discard(operationId),
  submit: () => bridge.submit(submission),
});

describe("the client of the read-only ChatGPT task", () => {
  it.each([
    [
      "prepare",
      {
        expiresAt: "2026-12-23T10:00:00.000Z",
        bytes: "4",
        contextCharacters: 4,
      },
      16_000,
      "CHATGPT_TASK_REQUIRES_REVIEW",
    ],
    ["approve", {}, 16_000, "CHATGPT_ACCOUNT_APPROVAL_UNCONFIRMED"],
    [
      "discard",
      { operationId, next: "discarded" },
      16_000,
      "CHATGPT_TASK_REQUIRES_REVIEW",
    ],
    [
      "submit",
      { started, dropped: false },
      30_000,
      "CHATGPT_CONVERSATION_REFUSED",
    ],
  ] as const)(
    "sends %s once under an operation ID",
    async (name, data, timeoutMs, failed) => {
      const f = fixture(data);
      await expect(calls(f.bridge)[name]()).resolves.toEqual({
        status: "done",
        value: data,
      });
      expect(f.request).toHaveBeenCalledExactlyOnceWith(
        `chat.readonly.${name}`,
        expect.objectContaining({ operationId }),
        expect.objectContaining({
          operationId: expect.any(String),
          timeoutMs,
        }),
      );
      const lost = fixture(data, new BridgeError("unknown", "lost"));
      await expect(calls(lost.bridge)[name]()).resolves.toEqual({
        status: "unknown",
        code: failed,
      });
      expect(lost.request).toHaveBeenCalledTimes(1);
      const unsent = fixture(
        data,
        new RequestNotSentError("request_deadline_expired"),
      );
      await expect(calls(unsent.bridge)[name]()).resolves.toMatchObject({
        status: "refused",
        code: failed,
      });
    },
  );

  it.each([
    ["reason", { code: "NO", dropped: true }, "done"],
    ["turn", { started, dropped: false }, "done"],
    ["neither", { dropped: false }, "unknown"],
    ["both", { started, code: "NO", dropped: false }, "unknown"],
    ["dropped turn", { started, dropped: true }, "unknown"],
    [
      "another model",
      {
        started: { ...started, selection: { ...selection, modelId: "other" } },
        dropped: false,
      },
      "unknown",
    ],
  ])("takes a submission with %s as %s", async (_name, data, status) => {
    await expect(calls(fixture(data).bridge).submit()).resolves.toMatchObject({
      status,
    });
  });
});

it("takes only an exact, consistent withdrawal decision", async () => {
  const busy = { operationId, next: "again", code: "CHATGPT_TASK_IN_PROGRESS" };
  const given = {
    operationId,
    next: "blocked",
    code: "CHATGPT_CONVERSATION_REFUSED",
  };
  for (const data of [busy, given])
    await expect(fixture(data).bridge.discard(operationId)).resolves.toEqual({
      status: "done",
      value: data,
    });
  for (const data of [
    {},
    { ...busy, operationId: "0".repeat(36) },
    { operationId, next: "again" },
    { ...busy, next: "discarded" },
    { ...given, next: "again" },
    { ...busy, next: "blocked" },
    { ...busy, next: "retry" },
  ])
    await expect(
      fixture(data).bridge.discard(operationId),
    ).resolves.toMatchObject({ status: "unknown" });
});
