import { afterEach, describe, expect, it, vi } from "vitest";
import {
  scriptedChatgptPorts,
  steadyRecord,
} from "../../../tests/support/chatgpt-configuration-ports";
import {
  failureOf,
  sliceScene,
} from "../../../tests/support/chatgpt-configuration-slice";
import { BridgeError } from "../bridge/client";
import { ReadConversationClient } from "../bridge/conversation";
import { ReadIntentBridge } from "../bridge/intent";
import type { Json, Outcome } from "../bridge/wire";
import { ConnectorSetupReplies } from "../connector/setup";
import { ReadAccountCommands } from "../chat/commands";
import {
  createConfigurationObserved,
  type ConfigurationObservedPorts,
} from "./observed";
import type {
  GoReadonlyConversation,
  PendingChatGptReadonlyTask,
} from "./ports";
import { createChatgptReadonly } from "./readonly";
import {
  done,
  preparedBridge,
  preparedPorts,
  stands,
} from "../../../tests/support/prepared";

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
    pendingAttachment: null as unknown,
    conversationFailure: null as ReturnType<typeof base.failure> | null,
    discards: true,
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
    pendingChatGptAttachmentTask: () => state.pendingAttachment as never,
    desktopAdmission: base.admission,
    configurationFailure: base.failure,
    chatGptConversationAdmissionFailure: () => state.conversationFailure,
    discardPreparedReadonlyTask: async () => {
      base.events.push("discard");
      return { status: state.discards ? "done" : "kept" };
    },
  });
  return { ...base, state, go, handler: createChatgptReadonly(ports) };
}

// Go's verdict on a preview past its ten minutes.
const expired = done({
  ...stands,
  code: "CHATGPT_TASK_PREVIEW_EXPIRED",
  drop: true,
});

function pending(): PendingChatGptReadonlyTask {
  return {
    goAdmission: { admission: "go" } as never,
    operationId,
    workspaceId,
    workspaceLabel: "fixture",
    relativePath: "notes.txt",
    bytes: 5,
    contextCharacters: 5,
    contextTruncated: false,
    excludedPaths: [],
    prompt: "prompt",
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

  it("returns the conversation admission failure before a pending attachment preview", async () => {
    const s = scene();
    s.state.conversationFailure = s.failure("CHATGPT_CONVERSATION_REFUSED");
    s.state.pendingAttachment = { operationId };
    expect(failureOf(await s.handler.configureReadonly(prepare))).toBe(
      "CHATGPT_CONVERSATION_REFUSED",
    );
    s.state.conversationFailure = null;
    expect(failureOf(await s.handler.configureReadonly(prepare))).toBe(
      "CHATGPT_TASK_PREVIEW_PENDING",
    );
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

  it("discards an expired preview on submit and reports it expired", async () => {
    const s = scene();
    s.state.pending = pending();
    s.go.current.mockResolvedValue(expired);
    const result = await s.handler.configureReadonly({
      kind: "chatgpt.submit-readonly-task",
      operationId,
      attemptId: attempt(0),
    });
    expect(failureOf(result)).toBe("CHATGPT_TASK_PREVIEW_EXPIRED");
    expect(s.events).toEqual(["discard"]);
  });

  it("requires review when an expired preview cannot be discarded", async () => {
    const s = scene();
    s.state.pending = pending();
    s.go.current.mockResolvedValue(expired);
    s.state.discards = false;
    const result = await s.handler.configureReadonly({
      kind: "chatgpt.submit-readonly-task",
      operationId,
      attemptId: attempt(0),
    });
    expect(failureOf(result)).toBe("CHATGPT_TASK_REQUIRES_REVIEW");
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
      client: { canWithdrawAdmission: vi.fn(() => true) } as never,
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

// The observed entry over the real read-intent transport and conversation
// client. Go and the browser are scripted replies; no real Send happens.
const busyCode = "CHAT_LIFECYCLE_BUSY";
const attempt = (n: number) => `00000000-0000-4000-8000-00000000001${n}`;
const context = { profileId: "profile", backendGeneration: "backend" };
const goAdmission = {
  ownerId: "owner",
  sessionId: "session",
  taskId: "task",
  taskEpoch: "1",
  participantId: "participant",
  turnId: "turn",
  generation: "1",
  admissionOperationId: "read-admission",
  storeRevision: "2",
};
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
const resolved = {
  admission: goAdmission,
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
    ownerId: goAdmission.ownerId,
    sessionId: goAdmission.sessionId,
    taskId: goAdmission.taskId,
    taskEpoch: goAdmission.taskEpoch,
    participantId: goAdmission.participantId,
    turnId: goAdmission.turnId,
    turnGeneration: goAdmission.generation,
    operationId: goAdmission.admissionOperationId,
  },
};

type Reply = (outcome: Outcome) => Outcome | Promise<Outcome>;
const accepted: Reply = (o) => o;
const answered =
  (status: Outcome["status"], code: string): Reply =>
  (o) => ({ ...o, status, code, data: null });
const busy = answered("refused", busyCode);

function submitting() {
  const base = sliceScene();
  const preview: PendingChatGptReadonlyTask = {
    ...pending(),
    workspaceId: base.snapshot.settings.computer.workspaces[0]!.workspaceId,
    goAdmission,
  };
  const state = {
    pending: preview as PendingChatGptReadonlyTask | null,
    conversation: null as GoReadonlyConversation | null,
    approval: "approved",
    digest: profile.configSHA256,
    resolve: accepted,
    promote: [] as Reply[],
  };
  let verdict: Partial<typeof stands> & { code?: string } = {};
  const go = preparedBridge({
    current: async () => done({ ...stands, ...verdict }),
  });
  const says = (code: string) => {
    verdict = { code, drop: true };
  };
  const request = vi.fn(
    async (
      method: string,
      _body: unknown,
      options: { id: string; operationId: string },
    ) => {
      const promoting = method.endsWith("promote");
      const reply = promoting
        ? (state.promote.shift() ?? accepted)
        : state.resolve;
      return reply({
        requestId: options.id,
        operationId: options.operationId,
        context,
        status: "ok",
        data: structuredClone(promoting ? handle : resolved) as unknown as Json,
      });
    },
  );
  const bridge = new ReadIntentBridge({
    request,
    verifiedContext: context,
  } as never);
  const chat = {
    prepare: vi.fn(async () => ({ handle })),
    send: vi.fn(async () => undefined),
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
  const core = {
    chat,
    resolveReadIntent: bridge.resolve.bind(bridge),
    promoteReadIntent: bridge.promote.bind(bridge),
  };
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
    deepTestAcknowledgements: new Map(),
    deepTestRequests: new Map(),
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
  } as Partial<ConfigurationObservedPorts> as ConfigurationObservedPorts);
  const submit = (n: number) =>
    configureProductObserved({
      kind: "chatgpt.submit-readonly-task",
      operationId,
      attemptId: attempt(n),
    });
  const promotions = () =>
    request.mock.calls.filter(([method]) => method.endsWith("promote")).length;
  return {
    ...base,
    state,
    says,
    chat,
    submit,
    promotions,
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
  ])("shares one promotion between %s", async (_name, second) => {
    const s = submitting();
    const [first, again] = await Promise.all([s.submit(1), s.submit(second)]);
    expect(first).toMatchObject({ ok: true });
    expect(again).toEqual(first);
    expect(s.promotions()).toBe(1);
    expect(s.chat.send).toHaveBeenCalledTimes(1);
  });

  it("sends once when the owner clicks again after a busy Chat", async () => {
    const s = submitting();
    s.state.promote = [busy];
    expect(failureOf(await s.submit(1))).toBe("CHATGPT_CONVERSATION_BUSY");
    expect(s.state.conversation).toBeNull();
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
    expect(s.chat.prepare).not.toHaveBeenCalled();
    const sent = await s.submit(2);
    expect(sent).toMatchObject({
      ok: true,
      evidence: { kind: "chatgpt.readonly-conversation", operationId },
    });
    expect(s.promotions()).toBe(2);
    expect(s.chat.send).toHaveBeenCalledTimes(1);
    expect(await s.submit(3)).toEqual(sent);
    expect(s.promotions()).toBe(2);
  });

  it("lets the owner try as often as the Chat is busy", async () => {
    const s = submitting();
    s.state.promote = [busy, busy];
    expect(failureOf(await s.submit(1))).toBe("CHATGPT_CONVERSATION_BUSY");
    expect(failureOf(await s.submit(2))).toBe("CHATGPT_CONVERSATION_BUSY");
    expect(await s.submit(3)).toMatchObject({ ok: true });
    expect(s.promotions()).toBe(3);
    expect(s.chat.send).toHaveBeenCalledTimes(1);
  });

  it("answers a late copy of the busy click without promoting", async () => {
    const s = submitting();
    s.state.promote = [busy];
    const first = await s.submit(1);
    expect(await s.submit(1)).toEqual(first);
    expect(s.promotions()).toBe(1);
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    s.state.promote = [async (o) => (await held, o)];
    const second = s.submit(2);
    const late = s.submit(1);
    release();
    expect(await second).toMatchObject({ ok: true });
    expect(await late).toEqual(first);
    expect(await s.submit(1)).toEqual(first);
    expect(failureOf(first)).toBe("CHATGPT_CONVERSATION_BUSY");
    expect(s.promotions()).toBe(2);
    expect(s.chat.send).toHaveBeenCalledTimes(1);
  });

  it.each([
    [
      "a protocol fault that names a busy Chat",
      (() => {
        throw new BridgeError("refused", busyCode);
      }) as Reply,
      "CHATGPT_CONVERSATION_REFUSED",
    ],
    [
      "an unknown outcome that names a busy Chat",
      answered("unknown", busyCode),
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    ],
    [
      "another refusal",
      answered("refused", "CHAT_CONFLICT"),
      "CHATGPT_CONVERSATION_REFUSED",
    ],
    [
      "a lost reply",
      (() => {
        throw new Error("lost");
      }) as Reply,
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    ],
  ])("does not promote again after %s", async (_name, reply, code) => {
    const s = submitting();
    s.state.promote = [reply];
    const first = await s.submit(1);
    expect(failureOf(first)).toBe(code);
    expect(await s.submit(2)).toEqual(first);
    expect(s.promotions()).toBe(1);
    expect(s.chat.send).not.toHaveBeenCalled();
  });

  it("does not treat a busy resolution as a busy promotion", async () => {
    const s = submitting();
    s.state.resolve = busy;
    const first = await s.submit(1);
    expect(failureOf(first)).toBe("CHATGPT_CONVERSATION_REFUSED");
    expect(await s.submit(2)).toEqual(first);
    expect(s.promotions()).toBe(0);
  });

  it.each(["prepare", "send"] as const)(
    "does not promote again after a busy %s",
    async (step) => {
      const s = submitting();
      s.chat[step].mockRejectedValue(new BridgeError("refused", busyCode));
      const first = await s.submit(1);
      expect(failureOf(first)).toBe("CHATGPT_CONVERSATION_REFUSED");
      expect(await s.submit(2)).toEqual(first);
      expect(s.promotions()).toBe(1);
      expect(s.chat[step]).toHaveBeenCalledTimes(1);
    },
  );

  it("neither promotes nor sends again after a Send whose answer was lost", async () => {
    const s = submitting();
    s.chat.send.mockRejectedValue(new Error("lost"));
    const first = await s.submit(1);
    expect(failureOf(first)).toBe("CHATGPT_CONVERSATION_UNCONFIRMED");
    expect(await s.submit(1)).toEqual(first);
    expect(await s.submit(2)).toEqual(first);
    expect(s.promotions()).toBe(1);
    expect(s.chat.send).toHaveBeenCalledTimes(1);
  });

  type Scene = ReturnType<typeof submitting>;
  it.each([
    [
      "the preview expired",
      (s: Scene) => s.says("CHATGPT_TASK_PREVIEW_EXPIRED"),
      "CHATGPT_TASK_PREVIEW_EXPIRED",
    ],
    [
      "the account approval is gone",
      (s: Scene) => (s.state.approval = "observed"),
      "CHATGPT_ACCOUNT_CONFIRMATION_INVALID",
    ],
    [
      "the workspace changed",
      (s: Scene) => s.says("WORKSPACE_VERIFICATION_REQUIRED"),
      "WORKSPACE_VERIFICATION_REQUIRED",
    ],
    [
      "the model profile changed",
      (s: Scene) => (s.state.digest = "d".repeat(64)),
      "CHATGPT_ROUTE_UNAVAILABLE",
    ],
    [
      "an outcome is unknown",
      (s: Scene) => s.says("CHATGPT_TASK_REQUIRES_REVIEW"),
      "CHATGPT_TASK_REQUIRES_REVIEW",
    ],
  ])("checks again that %s", async (_name, change, code) => {
    const s = submitting();
    s.state.promote = [busy];
    await s.submit(1);
    change(s);
    expect(failureOf(await s.submit(2))).toBe(code);
    expect(s.promotions()).toBe(1);
    expect(s.chat.send).not.toHaveBeenCalled();
  });

  it("lets the owner discard the preview that a busy Chat left", async () => {
    const s = submitting();
    s.state.promote = [busy];
    await s.submit(1);
    expect(await s.cancel()).toMatchObject({ ok: true });
    expect(s.state.pending).toBeNull();
    expect(failureOf(await s.submit(2))).toBe("CHATGPT_TASK_PREVIEW_NOT_FOUND");
    expect(s.promotions()).toBe(1);
    // The preview is gone, so a late copy of the busy click finds nothing.
    expect(failureOf(await s.submit(1))).toBe("CHATGPT_TASK_PREVIEW_NOT_FOUND");
    expect(s.promotions()).toBe(1);
    expect(s.chat.send).not.toHaveBeenCalled();
  });

  it("leaves a conversation that another owner stored", async () => {
    const s = submitting();
    const successor = {} as GoReadonlyConversation;
    s.state.promote = [
      (o) => {
        s.state.conversation = successor;
        return busy(o);
      },
    ];
    expect(failureOf(await s.submit(1))).toBe("CHATGPT_CONVERSATION_BUSY");
    expect(s.state.conversation).toBe(successor);
  });
});
