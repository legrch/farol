import { mappedOperationOutcome } from "../../ipc/operations/outcomes";
import { configurationEffect } from "../../ipc/configuration/result";
import { BridgeError } from "../../engine/bridge/errors";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  scriptedChatgptPorts,
  steadyRecord,
} from "../../../../tests/support/chatgpt-configuration-ports";
import {
  failureOf,
  sliceScene,
} from "../../../../tests/support/chatgpt-configuration-slice";
import { ReadConversationClient } from "../../engine/bridge/chat/conversation";
import { ReadonlyTaskBridge } from "../../engine/bridge/chat/readonly";
import type { Json, Outcome } from "../../engine/bridge/wire";
import { ConnectorSetupReplies } from "../../computer/connector/setup";
import { ReadAccountCommands } from "../account/commands";
import {
  createConfigurationObserved,
  type ConfigurationObservedPorts,
} from "../../settings/observed";
import type {
  GoReadonlyConversation,
  PendingChatGptReadonlyTask,
} from "../../settings/conversation";
import { createChatgptReadonly } from "./commands";
import {
  preparedBridge,
  preparedPorts,
} from "../../../../tests/support/prepared";

afterEach(() => {
  vi.useRealTimers();
});

// Refusal order, expiry and cleanup order only; no Go core, native workspace
// or real ChatGPT page is involved.
const operationId = "00000000-0000-4000-8000-000000000001";
const workspaceId = "00000000-0000-4000-8000-000000000002";

function scene() {
  const base = sliceScene();
  const state = {
    route: {} as unknown,
    conversation: null as GoReadonlyConversation | null,
    pending: null as PendingChatGptReadonlyTask | null,
    conversationFailure: null as ReturnType<typeof base.failure> | null,
    kept: null as "CHATGPT_TASK_REQUIRES_REVIEW" | null,
  };
  const go = preparedBridge();
  const ports = scriptedChatgptPorts({
    ...preparedPorts(go),
    retainedConversation: steadyRecord(),
    configuration: () => base.configuration as never,
    chatGptRoute: () => state.route as never,
    goReadonlyConversation: () => state.conversation,
    setGoReadonlyConversation: (value) => {
      state.conversation = value;
      base.events.push(`conversation:${value === null ? "null" : "value"}`);
    },
    pendingChatGptReadonlyTask: () => state.pending,
    desktopAdmission: base.admission,
    configurationFailure: base.failure,
    chatGptConversationAdmissionFailure: () => state.conversationFailure,
    discardPreparedReadonlyTask: async () => {
      base.events.push("discard");
      return state.kept
        ? { status: "kept", next: "again", code: state.kept }
        : { status: "done" };
    },
  });
  return { ...base, state, go, handler: createChatgptReadonly(ports) };
}

function pending(): PendingChatGptReadonlyTask {
  return {
    operationId,
    workspaceId,
    workspaceLabel: "fixture",
    relativePath: "notes.txt",
    bytes: 5,
    contextCharacters: 5,
    excludedPaths: [],
    expiresAt: "2026-12-23T00:10:00.000Z",
    conversationMark: 0,
  };
}

const prepare = {
  kind: "chatgpt.prepare-readonly-task",
  workspaceId,
} as const;

describe("readonly slice", () => {
  it("refuses a prepare while a readonly conversation is retained", async () => {
    const s = scene();
    s.state.conversation = {} as never;
    expect(failureOf(await s.handler.configureReadonly(prepare))).toBe(
      "CHATGPT_TASK_IN_PROGRESS",
    );
  });

  it("refuses a prepare without a route, then with an occupied chat lane", async () => {
    const s = scene();
    s.state.route = null;
    expect(failureOf(await s.handler.configureReadonly(prepare))).toBe(
      "CHATGPT_ROUTE_UNAVAILABLE",
    );
    s.state.route = {};
    const lane = s.admission.reserveAdmitted("chatgpt-task");
    expect(failureOf(await s.handler.configureReadonly(prepare))).toBe(
      "CHATGPT_TASK_IN_PROGRESS",
    );
    lane.release();
  });

  it("refuses an unqualified prepare and releases the chat lane", async () => {
    const s = scene();
    expect(failureOf(await s.handler.configureReadonly(prepare))).not.toBe(
      null,
    );
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("refuses a submit without a matching preview and releases the chat lane", async () => {
    const s = scene();
    const result = await s.handler.configureReadonly({
      kind: "chatgpt.submit-readonly-task",
      operationId,
      attemptId: attempt(0),
    });
    expect(failureOf(result)).toBe("CHATGPT_TASK_PREVIEW_NOT_FOUND");
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("answers again only for the pending operation when a local lane holds Discard off", async () => {
    const s = scene();
    s.state.pending = pending();
    const lane = s.admission.reserveAdmitted("chatgpt-task");
    const kind = "chatgpt.cancel-readonly-task";
    try {
      expect(
        await s.handler.configureReadonly({ kind, operationId }),
      ).toMatchObject({
        ok: false,
        error: "CHATGPT_TASK_IN_PROGRESS",
        discard: { operationId, next: "again" },
      });
      expect(
        await s.handler.configureReadonly({ kind, operationId: workspaceId }),
      ).not.toHaveProperty("discard");
      expect(s.events).toEqual([]);
    } finally {
      lane.release();
    }
  });

  it("requires review when a cancelled preview cannot be discarded", async () => {
    const s = scene();
    s.state.pending = pending();
    s.state.kept = "CHATGPT_TASK_REQUIRES_REVIEW";
    const result = await s.handler.configureReadonly({
      kind: "chatgpt.cancel-readonly-task",
      operationId,
    });
    expect(failureOf(result)).toBe("CHATGPT_TASK_REQUIRES_REVIEW");
    expect(result).toMatchObject({ discard: { operationId, next: "again" } });
    expect(s.events).toEqual(["discard"]);
  });

  it("refuses a cancel for an unknown preview", async () => {
    const s = scene();
    const result = await s.handler.configureReadonly({
      kind: "chatgpt.cancel-readonly-task",
      operationId,
    });
    expect(failureOf(result)).toBe("CHATGPT_TASK_PREVIEW_NOT_FOUND");
  });

  it("drops the retained conversation only when it still holds the cancelled preview", async () => {
    const s = scene();
    const task = pending();
    s.state.pending = task;
    s.state.conversation = {
      pending: task,
      operationId,
      core: {} as never,
      client: {} as never,
      start: Promise.resolve(s.failure("SETTINGS_UNAVAILABLE")),
    };
    const result = await s.handler.configureReadonly({
      kind: "chatgpt.cancel-readonly-task",
      operationId,
    });
    expect(result).toMatchObject({ ok: true });
    expect(s.events).toEqual(["discard", "conversation:null"]);
  });
});

// The observed entry over the real transport of the read-only commands and the
// conversation client. Go and the browser are scripted replies; no real Send
// happens. What Go judges and sends is apps/engine/modules/chat/app/services/read's.
const busyCode = "CHATGPT_CONVERSATION_BUSY";
const attempt = (n: number) => `00000000-0000-4000-8000-00000000001${n}`;
const context = { profileId: "profile", backendGeneration: "backend" };
const required = { model: true, effort: true, mode: false, connector: false };
const selection = {
  provider: "farol",
  alias: "chatgpt",
  accountId: "account",
  modelId: "controlled-model",
  effort: "low",
  mode: "",
  toolsEnabled: false,
  connectorId: "",
  connectorGrantId: "",
};
const chosen = {
  selection,
  resolution: {
    requestedAlias: "chatgpt",
    requestedExecutor: "browser",
    requestedEffort: "",
    requestedMode: "",
    resolved: selection,
    configSHA256: "a".repeat(64),
    translationId: "controlled",
  },
  required,
};
const profile = {
  configSHA256: "a".repeat(64),
  policy: {
    defaultHarness: "browser",
    harnesses: [
      {
        name: "browser",
        defaultModel: "chatgpt",
        models: [
          { alias: "chatgpt", model: "controlled-model", defaultEffort: "low" },
        ],
      },
    ],
  },
  profiles: [
    {
      id: "controlled",
      executor: "browser",
      runtimeModel: "controlled-model",
      modelId: "controlled-model",
      defaultEffort: "low",
      mode: "",
      efforts: [{ requested: "low", resolved: "low" }],
      required,
    },
  ],
};
const handle = {
  handleId: "conversation-handle",
  binding: {
    ...context,
    ownerId: "owner",
    sessionId: "session",
    taskId: operationId,
    taskEpoch: "1",
    participantId: "participant",
    turnId: "turn",
    turnGeneration: "1",
    operationId: "read-admission",
  },
};

type Reply = (outcome: Outcome) => Outcome | Promise<Outcome>;
const answered =
  (status: Outcome["status"], code: string): Reply =>
  (o) => ({ ...o, status, code, data: null });
// The done answer of one submit command: a started turn, or why there is none.
const submitted =
  (data: object): Reply =>
  (o) => ({ ...o, data: structuredClone(data) as Json });
const started = { handle, ...chosen };
const sent = submitted({ started, dropped: false });
const over = (code: string, dropped = false) => submitted({ code, dropped });
const busy = over(busyCode);

function submitting() {
  const base = sliceScene();
  const preview: PendingChatGptReadonlyTask = {
    ...pending(),
    workspaceId: base.snapshot.settings.computer.workspaces[0]!.workspaceId,
  };
  const state = {
    pending: preview as PendingChatGptReadonlyTask | null,
    conversation: null as GoReadonlyConversation | null,
    approval: "approved",
    digest: profile.configSHA256,
    replies: [] as Reply[],
  };
  const go = preparedBridge();
  const request = vi.fn(
    async (
      _method: string,
      _body: unknown,
      options: { id: string; operationId: string },
    ) =>
      (state.replies.shift() ?? sent)({
        requestId: options.id,
        operationId: options.operationId,
        context,
        status: "ok",
        data: null,
      }),
  );
  const bridge = new ReadonlyTaskBridge({
    request,
    verifiedContext: context,
  } as never);
  const chat = {
    observe: vi.fn(async () => ({})),
    state: vi.fn(async () => ({
      handle,
      conversationId: "conversation",
      phase: "running",
      hasResult: false,
      deliveryAcknowledged: false,
      lifecycleSettled: false,
      released: false,
      followReady: false,
    })),
    events: vi.fn(async () => ({ handle, frames: [] })),
  };
  const core = { chat, readonlyTask: bridge };
  const readonly = createChatgptReadonly(
    scriptedChatgptPorts({
      ...preparedPorts(go),
      retainedConversation: steadyRecord(),
      chatGptConversationAdmissionFailure: () =>
        state.conversation ? base.failure("CHATGPT_TASK_IN_PROGRESS") : null,
      configuration: () => base.configuration as never,
      chatGptRoute: () => ({}) as never,
      chatGptE2eOrigin: () => null,
      desktopGoCore: () => core as never,
      goChatStartupProfile: () => ({ snapshot: profile }) as never,
      captureChatStartupProfile: () =>
        ({
          snapshot: { ...profile, configSHA256: state.digest },
        }) as never,
      goReadonlyConversation: () => state.conversation,
      setGoReadonlyConversation: (value) => {
        state.conversation = value;
      },
      pendingChatGptReadonlyTask: () => state.pending,
      setPendingChatGptReadonlyTask: (value) => {
        state.pending = value;
      },
      desktopAdmission: base.admission,
      readonlyAccountConfirmations: {
        get: () => ({ projection: () => ({ state: state.approval }) }),
      } as never,
      configurationFailure: base.failure,
      discardPreparedReadonlyTask: async () => {
        state.pending = null;
        return { status: "done" };
      },
      ReadConversationClient,
    }),
  );
  const { configureProductObserved } = createConfigurationObserved({
    configureNewProductRequest: (value) =>
      readonly.configureReadonly(value as never),
    configurationFailure: base.failure,
    cancelStartupConnectorResume: () => {},
    suppressConnectorTransportCurrent: () => {},
    invalidateConnectorTransport: () => {},
    connectorSetupReplies: new ConnectorSetupReplies(),
    directChatStart: () => null,
    goReadonlyConversation: () => state.conversation,
    pendingChatGptReadonlyTask: () => state.pending,
    readonlyAccountCommands: new ReadAccountCommands(),
    lostChat: { answer: () => null },
  } as Partial<ConfigurationObservedPorts> as ConfigurationObservedPorts);
  const submit = (n: number) =>
    configureProductObserved({
      kind: "chatgpt.submit-readonly-task",
      operationId,
      attemptId: attempt(n),
    });
  // How often Go was asked to send the preview, and what it was told last.
  const asked = () =>
    request.mock.calls.filter(([method]) => method === "chat.readonly.submit")
      .length;
  const told = () => request.mock.calls.at(-1)![1];
  return {
    ...base,
    state,
    chat,
    submit,
    asked,
    told,
    cancel: () =>
      configureProductObserved({
        kind: "chatgpt.cancel-readonly-task",
        operationId,
      }),
  };
}

describe("readonly submit after a busy Chat", () => {
  it.each([
    ["one click delivered twice", 1],
    ["two clicks", 2],
  ])("shares one command between %s", async (_name, second) => {
    const s = submitting();
    const [first, again] = await Promise.all([s.submit(1), s.submit(second)]);
    expect(first).toMatchObject({ ok: true });
    expect(again).toEqual(first);
    expect(s.asked()).toBe(1);
    expect(s.chat.observe).not.toHaveBeenCalled();
  });

  it("asks once more when the owner clicks again after a busy Chat", async () => {
    const s = submitting();
    s.state.replies = [busy];
    expect(failureOf(await s.submit(1))).toBe("CHATGPT_CONVERSATION_BUSY");
    expect(s.state.conversation).toBeNull();
    expect(s.state.pending).not.toBeNull();
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
    const answer = await s.submit(2);
    expect(answer).toMatchObject({
      ok: true,
      evidence: { kind: "chatgpt.readonly-conversation", operationId },
    });
    expect(s.asked()).toBe(2);
    expect(await s.submit(3)).toEqual(answer);
    expect(s.asked()).toBe(2);
  });

  it("lets the owner try as often as the Chat is busy", async () => {
    const s = submitting();
    s.state.replies = [busy, busy];
    expect(failureOf(await s.submit(1))).toBe("CHATGPT_CONVERSATION_BUSY");
    expect(failureOf(await s.submit(2))).toBe("CHATGPT_CONVERSATION_BUSY");
    expect(await s.submit(3)).toMatchObject({ ok: true });
    expect(s.asked()).toBe(3);
  });

  it("answers a late copy of the busy click without asking", async () => {
    const s = submitting();
    s.state.replies = [busy];
    const first = await s.submit(1);
    expect(await s.submit(1)).toEqual(first);
    expect(s.asked()).toBe(1);
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    s.state.replies = [async (o) => (await held, sent(o))];
    const second = s.submit(2);
    const late = s.submit(1);
    release();
    expect(await second).toMatchObject({ ok: true });
    expect(await late).toEqual(first);
    expect(await s.submit(1)).toEqual(first);
    expect(failureOf(first)).toBe("CHATGPT_CONVERSATION_BUSY");
    expect(s.asked()).toBe(2);
  });

  it.each([
    [
      "a refused command",
      answered("refused", "CHAT_CONFLICT"),
      "CHATGPT_TASK_JOURNAL_FAILED",
      2,
    ],
    [
      "an unknown outcome that names a busy Chat",
      answered("unknown", busyCode),
      "CHATGPT_CONVERSATION_UNCONFIRMED",
      1,
    ],
    [
      "a refused turn",
      over("CHATGPT_CONVERSATION_REFUSED"),
      "CHATGPT_CONVERSATION_REFUSED",
      2,
    ],
    [
      "a lost reply",
      (() => {
        throw new Error("lost");
      }) as Reply,
      "CHATGPT_CONVERSATION_UNCONFIRMED",
      1,
    ],
  ])("answers the next click after %s", async (_name, reply, code, asked) => {
    const s = submitting();
    s.state.replies = [reply, reply];
    const first = await s.submit(1);
    expect(failureOf(first)).toBe(code);
    const again = await s.submit(2);
    expect(again).toEqual(
      !first.ok && first.readPreview
        ? {
            ...first,
            readPreview: { ...first.readPreview, attemptId: attempt(2) },
          }
        : first,
    );
    expect(s.asked()).toBe(asked);
    expect(s.chat.observe).not.toHaveBeenCalled();
  });

  it("asks for no step of the turn that Go started", async () => {
    const s = submitting();
    expect(await s.submit(1)).toMatchObject({ ok: true });
    expect(s.asked()).toBe(1);
    expect(s.chat.observe).not.toHaveBeenCalled();
  });

  it("asks nothing again when the sent turn cannot be read", async () => {
    const s = submitting();
    s.chat.state.mockRejectedValue(new Error("lost"));
    const first = await s.submit(1);
    expect(failureOf(first)).toBe("CHATGPT_CONVERSATION_UNCONFIRMED");
    expect(await s.submit(1)).toEqual(first);
    expect(await s.submit(2)).toEqual(first);
    expect(s.asked()).toBe(1);
  });

  type Scene = ReturnType<typeof submitting>;
  it.each([
    [
      "the preview expired",
      (s: Scene) => {
        s.state.replies = [over("CHATGPT_TASK_PREVIEW_EXPIRED", true)];
      },
      "CHATGPT_TASK_PREVIEW_EXPIRED",
      { asked: 2, dropped: true, confirmed: true },
    ],
    [
      "the account approval is gone",
      (s: Scene) => {
        s.state.approval = "observed";
        s.state.replies = [over("CHATGPT_ACCOUNT_CONFIRMATION_INVALID")];
      },
      "CHATGPT_ACCOUNT_CONFIRMATION_INVALID",
      { asked: 2, dropped: false, confirmed: false },
    ],
    [
      "the workspace changed",
      (s: Scene) => {
        s.state.replies = [over("WORKSPACE_VERIFICATION_REQUIRED", true)];
      },
      "WORKSPACE_VERIFICATION_REQUIRED",
      { asked: 2, dropped: true, confirmed: true },
    ],
    [
      "the model profile changed",
      (s: Scene) => {
        s.state.digest = "d".repeat(64);
      },
      "CHATGPT_ROUTE_UNAVAILABLE",
      { asked: 1, dropped: false, confirmed: true },
    ],
    [
      "an outcome is unknown",
      (s: Scene) => {
        s.state.replies = [over("CHATGPT_TASK_REQUIRES_REVIEW", true)];
      },
      "CHATGPT_TASK_REQUIRES_REVIEW",
      { asked: 2, dropped: true, confirmed: true },
    ],
  ])("checks again that %s", async (_name, change, code, want) => {
    const s = submitting();
    s.state.replies = [busy];
    await s.submit(1);
    change(s);
    expect(failureOf(await s.submit(2))).toBe(code);
    expect(s.asked()).toBe(want.asked);
    expect(s.told()).toMatchObject({ confirmed: want.confirmed });
    expect(s.state.pending === null).toBe(want.dropped);
    expect(s.state.conversation).toBeNull();
  });

  it("lets the owner discard the preview that a busy Chat left", async () => {
    const s = submitting();
    s.state.replies = [busy];
    await s.submit(1);
    expect(await s.cancel()).toMatchObject({ ok: true });
    expect(s.state.pending).toBeNull();
    expect(failureOf(await s.submit(2))).toBe("CHATGPT_TASK_PREVIEW_NOT_FOUND");
    // The preview is gone, so a late copy of the busy click finds nothing.
    expect(failureOf(await s.submit(1))).toBe("CHATGPT_TASK_PREVIEW_NOT_FOUND");
    expect(s.asked()).toBe(1);
  });

  it("leaves a conversation that another owner stored", async () => {
    const s = submitting();
    const successor = {} as GoReadonlyConversation;
    s.state.replies = [
      (o) => {
        s.state.conversation = successor;
        return busy(o);
      },
    ];
    expect(failureOf(await s.submit(1))).toBe("CHATGPT_CONVERSATION_BUSY");
    expect(s.state.conversation).toBe(successor);
  });
});

describe("the next click belongs to the answered preview", () => {
  it.each([
    [busy, "busy"],
    [over("CHATGPT_CONVERSATION_REFUSED"), "send"],
    [answered("refused", "CHATGPT_CONVERSATION_REFUSED"), "preserved"],
    [answered("refused", busyCode), "preserved"],

    [over("CHATGPT_TASK_REQUIRES_REVIEW", true), "dropped"],
    [over("SETTINGS_UNAVAILABLE"), "preserved"],
  ] as const)("carries the exact decision for %s", async (reply, next) => {
    const s = submitting();
    s.state.replies = [reply];
    const first = await s.submit(1);
    expect(first).toMatchObject({
      ok: false,
      readPreview: { operationId, attemptId: attempt(1), next },
    });
    expect(failureOf(first) === busyCode).toBe(next === "busy");
    expect(s.asked()).toBe(1);
    if (next === "send") {
      expect(await s.submit(1)).toEqual(first);
      expect(s.asked()).toBe(1);
      expect(await s.submit(2)).toMatchObject({ ok: true });
      expect(s.asked()).toBe(2);
    }
  });

  it("holds the exact preview for review even without a conversation", async () => {
    const s = submitting();
    s.state.replies = [answered("unknown", "CHATGPT_TASK_REQUIRES_REVIEW")];
    const first = await s.submit(1);
    expect(first).toMatchObject({
      readPreview: { operationId, next: "review" },
    });
    expect(await s.submit(2)).toEqual({
      ...first,
      readPreview: { operationId, attemptId: attempt(2), next: "review" },
    });
    expect(s.asked()).toBe(1);
    expect(await s.cancel()).toMatchObject({ ok: true });
  });

  it("holds a started turn even if a later read says refused", async () => {
    const s = submitting();
    s.chat.state.mockRejectedValue(new BridgeError("refused", busyCode));
    const first = await s.submit(1);
    expect(failureOf(first)).toBe("CHATGPT_CONVERSATION_UNCONFIRMED");
    expect(configurationEffect(first)).toBe("unknown");
    expect(mappedOperationOutcome(failureOf(first))).toBe("unknown");
    expect(first).toMatchObject({
      readPreview: { operationId, attemptId: attempt(1), next: "given" },
    });
    expect(await s.submit(2)).toEqual(first);
    expect(s.asked()).toBe(1);
  });
});

it("does not submit after an unresolved discard, even with a fresh click", async () => {
  const s = scene();
  s.state.pending = pending();
  s.state.kept = "CHATGPT_TASK_REQUIRES_REVIEW";
  await s.handler.configureReadonly({
    kind: "chatgpt.cancel-readonly-task",
    operationId,
  });
  const result = await s.handler.configureReadonly({
    kind: "chatgpt.submit-readonly-task",
    operationId,
    attemptId: attempt(1),
  });
  expect(result).toMatchObject({
    readPreview: { operationId, next: "review" },
  });
  expect(s.events).toEqual(["discard"]);
});

it.each([
  "CHATGPT_CONVERSATION_UNCONFIRMED",
  busyCode,
  "SETTINGS_UNAVAILABLE",
  "OTHER",
])("holds both owners on contradictory drop %s", async (code) => {
  const s = submitting();
  const pending = s.state.pending;
  s.state.replies = [over(code, true)];
  const first = await s.submit(1);
  expect(failureOf(first)).toBe("CHATGPT_CONVERSATION_UNCONFIRMED");
  expect(s.state.pending).toBe(pending);
  expect(s.state.conversation).toMatchObject({ pending });
  expect(await s.submit(2)).toEqual(first);
  expect(s.asked()).toBe(1);
});
