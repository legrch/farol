import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  scriptedChatgptPorts,
  steadyRecord,
} from "../../../tests/support/chatgpt-configuration-ports";
import { ledgerBridge } from "../../../tests/support/ledger";
import {
  done as answered,
  prepared as preparedTask,
  permitted,
  finished,
  preparedBridge,
  stands,
} from "../../../tests/support/prepared";
import { createPreparedTasks, type PreparedBridge } from "../chat/prepared";
import { PreparedTaskBridge } from "../bridge/prepared";
import { createCleanups } from "../host/cleanups";
import { deepFixture } from "../../../tests/support/deep-test-fixture";
import {
  classifyConfigurationResponse,
  configurationEffectOutcome,
} from "../../../src/ui/outcome";
import type { ConfigurationChatgptPorts } from "./chatgpt";
import type { ReadonlyDiscard } from "../chat/readonly";
import { createRetainedConversation } from "../chat/retained";
import { taskFacts } from "../chat/facts";
import { createChatGptSession } from "../chat/session";
import type { RetainedAnswer } from "../bridge/retained";
import { createOperationLedger } from "../chat/ledger";
import {
  fixtureBuildId,
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../../../tests/fixtures/guided-onboarding";
import {
  ProductConfigurationResultSchema,
  ProductSettingsSchema,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import type { AccountObservationConfirmation } from "../chat/confirmation";
import { BridgeError } from "../bridge/client";
import type { ReadConversationClient } from "../bridge/conversation";
import type { LedgerAnswer } from "../bridge/operation";
import type {
  ChatReadonlyPrepared,
  ChatReadonlySubmitted,
  ChatStarted,
  ChatTaskFinish,
  ChatTaskPage,
} from "../bridge/wire";
// <task-import>
import type { ReadAccountConfirmation } from "../chat/verification";
// </task-import>
import {
  createConfigurationChatgpt,
  type ChatgptConfigurationCommand,
  type DirectChatStart,
  type GoReadonlyConversation,
  type PendingChatGptAttachmentTask,
  type PendingChatGptReadonlyTask,
} from "./chatgpt";
import { openAdmission } from "../../../tests/support/desktop-admission";

// These scripted ports cover command routing, refusal order, reservation order
// and one-shot handling only. They do not qualify a real ChatGPT page, the Go
// core, its ledger, a native filesystem, a live provider or a
// production profile.
beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-24T10:00:00.000Z"));
});
afterEach(() => {
  vi.useRealTimers();
});

const uuid = (n: number) =>
  `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
const operationId = uuid(1);
const sessionId = uuid(2);
const confirmationId = uuid(3);
const handleId = uuid(4);
const verifiedDigest = "c".repeat(64);

type Settings = ReturnType<typeof guidedSettingsFixture>;
type Patch = Readonly<{
  chatgpt?: object;
  computer?: object;
  computerSetup?: object;
  revision?: number;
}>;

function settings(patch: Patch = {}): Settings {
  const base = guidedSettingsFixture();
  return ProductSettingsSchema.parse({
    ...base,
    revision: patch.revision ?? base.revision,
    computer: { ...base.computer, ...patch.computer },
    setup: {
      ...base.setup,
      chatgpt: { ...base.setup.chatgpt, ...patch.chatgpt },
      computer: { ...base.setup.computer, ...patch.computerSetup },
    },
  });
}

type Snapshot =
  | Readonly<{ status: "ready"; settings: Settings }>
  | Readonly<{ status: "error"; error: string }>;
const ready = (patch?: Patch): Snapshot => ({
  status: "ready",
  settings: settings(patch),
});
const unavailable: Snapshot = {
  status: "error",
  error: "SETTINGS_READ_FAILED",
};

function command(value: object): ChatgptConfigurationCommand {
  return value as ChatgptConfigurationCommand;
}

function failureOf(result: ProductConfigurationResult) {
  return result.ok ? null : result.error;
}

const projection = (cursor = "0") => ({
  handle: {
    handleId,
    binding: {
      profileId: uuid(10),
      backendGeneration: uuid(11),
      ownerId: uuid(12),
      sessionId,
      taskId: uuid(13),
      taskEpoch: "1",
      participantId: uuid(14),
      turnId: uuid(15),
      operationId,
      turnGeneration: "1",
    },
  },
  state: {
    conversationId: "conversation",
    phase: "running",
    hasResult: false,
    deliveryAcknowledged: false,
    lifecycleSettled: false,
    released: false,
    followReady: false,
  },
  frames: [],
  cursor,
});

type ConfirmationInput = Readonly<{
  current(): boolean;
  read(): Promise<unknown>;
  commit(input: {
    confirmedPrincipalKey: string;
    observation: unknown;
  }): Promise<unknown>;
}>;

function ledgerFake(events: string[]) {
  const done = (value: unknown = {}) => ({
    status: "done" as const,
    value: value as never,
  });
  return ledgerBridge({
    begin: async (operationId, test) => {
      events.push(`check.begin:${operationId}:${test}`);
      return done();
    },
    intent: async (operationId) => {
      events.push(`check.intent:${operationId}`);
      return done({ granted: true });
    },
    finish: async (operationId, result) => {
      events.push(`check.finish:${operationId}:${JSON.stringify(result)}`);
      return done({ loaded: true });
    },
    acknowledge: async (_attempt, operationId) => {
      events.push(`ledger.acknowledge:${operationId}`);
      return done();
    },
  });
}

// The turn Go started for the read-only task, as the client is given it.
const startedTurn = {
  handle: { handleId, binding: { taskId: operationId } },
} as unknown as ChatStarted;
const done = { status: "done" as const };
const kept = {
  status: "kept" as const,
  code: "CHATGPT_TASK_REQUIRES_REVIEW" as const,
};
const refused = (code = "CHATGPT_TASK_JOURNAL_FAILED") => ({
  status: "refused" as const,
  code,
});
const unanswered = {
  status: "unknown" as const,
  code: "CHATGPT_TASK_JOURNAL_FAILED",
};

// One scene scripts every port; a test changes only what its branch reads.
// `events` records the order of the effects that matter.
function scene() {
  const events: string[] = [];
  const admission = openAdmission({
    chatGptReadonlyTask: () => false,
    directChatStart: () => false,
    chatGptAttachmentTask: () => false,
    workspaceEdit: () => false,
    codexAgent: () => false,
    hostCheck: () => false,
    connectorStart: () => false,
    engineRestart: () => false,
    engineDown: () => false,
  });
  const route = {
    open: vi.fn(async (): Promise<{ status: string }> => {
      events.push("route.open");
      return { status: "opened" };
    }),
    openForSignIn: vi.fn(async (title: string): Promise<{ status: string }> => {
      events.push(`route.openForSignIn:${title}`);
      return { status: "opened" };
    }),
    pageLost: vi.fn(() => false),
    retryFailedOpen: vi.fn(async (): Promise<{ status: string }> => {
      events.push("route.retryFailedOpen");
      return { status: "opened" };
    }),
    observe: vi.fn(
      async (): Promise<{ state: string; code: string | null }> => ({
        state: "authenticated",
        code: null,
      }),
    ),
    observeSignInStatus: vi.fn(
      async (): Promise<{
        state: string;
        binding: { documentGeneration: number; sequence: number } | null;
      }> => ({
        state: "authenticated",
        binding: { documentGeneration: 7, sequence: 2 },
      }),
    ),
    isCurrentSignInStatus: vi.fn((_observation: unknown) => true),
    returnFromSignIn: vi.fn(() => true),
    toggleSidebar: vi.fn(async () => true),
    resetConversation: vi.fn(() => {
      events.push("route.resetConversation");
    }),
    observeAccount: vi.fn(async () => ({ observed: true })),
    runReadonlyTask: vi.fn(
      async (..._arguments: unknown[]): Promise<Record<string, unknown>> => {
        events.push("route.runReadonlyTask");
        return {
          state: "completed",
          code: null,
          deltaCount: 3,
          observedCharacters: 42,
        };
      },
    ),
    currentConversationUrl: vi.fn(() => null),
  };
  const core = {
    chat: { chat: true },
    prepareReadonlyTask: vi.fn(
      async (_command: {
        operationId: string;
      }): Promise<LedgerAnswer<ChatReadonlyPrepared>> =>
        answered({
          expiresAt: preparedTask.expiresAt,
          bytes: "9",
          contextCharacters: 9,
        }),
    ),
    readonlyTask: {
      approve: vi.fn(async (_command: unknown) => answered({})),
      submit: vi.fn(
        async (
          _command: unknown,
        ): Promise<LedgerAnswer<ChatReadonlySubmitted>> =>
          answered({ started: startedTurn, dropped: false, sent: true }),
      ),
    },
  };
  const profileSnapshot = {
    configSHA256: verifiedDigest,
    policy: { policy: true },
    profiles: [{ profile: true }],
  };
  const state = {
    snapshot: ready() as Snapshot,
    route: route as unknown,
    core: core as unknown,
    profile: { snapshot: profileSnapshot } as unknown,
    capture: vi.fn((_input: unknown): unknown => ({
      snapshot: profileSnapshot,
    })),
    e2eOrigin: "http://127.0.0.1:4100" as string | null,
    directChatStart: null as DirectChatStart | null,
    goReadonlyConversation: null as GoReadonlyConversation | null,
    pendingReadonly: null as PendingChatGptReadonlyTask | null,
    pendingAttachment: null as PendingChatGptAttachmentTask | null,
    recoverable: null as unknown,
    observationPersisted: false,
    connectorServing: false,
    removeRecord: vi.fn(
      async (): Promise<{ dismissed: string | null } | null> => ({
        dismissed: null,
      }),
    ),
    record: steadyRecord((): Promise<{ dismissed: string | null } | null> =>
      state.removeRecord(),
    ) as ConfigurationChatgptPorts["retainedConversation"],
    conversation: "untouched" as unknown,
    ledger: ledgerFake(events) as ReturnType<typeof ledgerFake> | null,
    go: null as PreparedBridge | null,
    signInGeneration: 0,
    signInOpenGeneration: null as number | null,
    signInOutcome: "untouched" as unknown,
    selectedTaskId: "",
    browserHome: false,
    setupSignInCheck: "untouched" as unknown,
    embedded: true,
    conversationFailure: null as ProductConfigurationResult | null,
    // The product's own rule, for a scene whose conversation it must see.
    admissionFailure: null as (() => ProductConfigurationResult | null) | null,
    liveRoutes: new Map<string, unknown>(),
    confirmationScript: {
      inspect: async (): Promise<unknown> => ({
        confirmationId,
        state: "observed",
      }),
      confirm: async (_id: string): Promise<unknown> => projection(),
    },
    clientScript: {
      startAuthorized: vi.fn(async (_input: unknown) => projection("1")),
      follow: vi.fn(async (..._arguments: unknown[]) => projection("2")),
      progress: vi.fn(async (..._arguments: unknown[]) => projection("3")),
      acknowledge: vi.fn(async (..._arguments: unknown[]) => undefined),
      snapshot: vi.fn(async (..._arguments: unknown[]) => projection("4")),
      start: vi.fn(async (submit: () => Promise<unknown>) => {
        await submit();
        return projection("5");
      }),
    },
  };
  const observations: { input: ConfirmationInput }[] = [];
  class FakeObservation {
    constructor(readonly input: ConfirmationInput) {
      observations.push(this);
    }
    async inspect() {
      events.push("observation.inspect");
      return state.confirmationScript.inspect();
    }
    async confirm(id: string) {
      events.push(`observation.confirm:${id}`);
      return state.confirmationScript.confirm(id);
    }
  }
  const clients: { args: unknown[]; client: unknown }[] = [];
  class FakeClient {
    constructor(...args: unknown[]) {
      clients.push({ args, client: this });
    }
    startAuthorized = state.clientScript.startAuthorized;
    follow = state.clientScript.follow;
    progress = state.clientScript.progress;
    acknowledge = state.clientScript.acknowledge;
    snapshot = state.clientScript.snapshot;
    start = state.clientScript.start;
  }
  const failure = (error: string): ProductConfigurationResult =>
    ProductConfigurationResultSchema.parse({
      ok: false,
      error,
      snapshot:
        state.snapshot.status === "ready"
          ? state.snapshot
          : { status: "error", error: "SETTINGS_READ_FAILED" },
    });
  const okResult = (extra: object = {}) => ({
    ok: true,
    snapshot: state.snapshot,
    ...extra,
  });
  const configuration = {
    snapshot: vi.fn(() => state.snapshot),
    markSetupVisited: vi.fn(async (step: string) => {
      events.push(`markSetupVisited:${step}`);
      return okResult();
    }),
    recordChatGptObservation: vi.fn(async (observation: unknown) => {
      events.push(`recordChatGptObservation:${JSON.stringify(observation)}`);
      return okResult();
    }),
  };
  // <task-state>
  const staged = {
    operationId: uuid(20),
    attachments: preparedTask.files.map((file) => ({
      ...file,
      bytes: Number(file.bytes),
    })),
  };
  const go = preparedBridge({
    prepare: async (command) => {
      events.push(`go.prepare:${command.kind}`);
      return answered(preparedTask);
    },
    submit: async (command) => {
      events.push(`go.submit:${command.operationId}`);
      return answered(permitted);
    },
    finish: async (command) => {
      events.push(`go.finish:${JSON.stringify(command)}`);
      return answered(finished(command));
    },
    cancel: async (id, keepRecord) => {
      events.push(`go.cancel:${id}:${keepRecord ? "keep" : "discard"}`);
      return answered({ removed: true });
    },
  });
  const task = {
    staged,
    go,
    selected: ["/fixture/a.txt"] as readonly string[] | "cancelled" | "invalid",
    select: vi.fn(),
    discardReadonly: vi.fn(async (pending: { operationId: string }) => {
      events.push(`discardReadonly:${pending.operationId}`);
      return { status: "done" } as ReadonlyDiscard;
    }),
    current: vi.fn(async (..._arguments: unknown[]) => true),
    readonlyFile: "docs/readme.md" as string | "cancelled" | "invalid",
    pick: vi.fn(),
    accountConfirmations: new WeakMap<object, unknown>(),
    confirmations: [] as {
      input: {
        current(): Promise<boolean>;
        read(): Promise<unknown>;
        approve(input: unknown): Promise<unknown>;
      };
      inspect: ReturnType<typeof vi.fn>;
      confirm: ReturnType<typeof vi.fn>;
    }[],
    // What the page of a finished task shows; null: it may not be kept.
    page: { routed: true } as ChatTaskPage | null,
    // Holds the conversation's retention open, between a Send and its result.
    retention: Promise.resolve() as Promise<void>,
    inspectAccount: async (): Promise<unknown> => undefined,
    confirmAccount: async (_id: string): Promise<unknown> => undefined,
  };
  class FakeAccountConfirmation {
    readonly input: (typeof task.confirmations)[number]["input"];
    readonly inspect = vi.fn(async () => task.inspectAccount());
    readonly confirm = vi.fn(async (id: string) => task.confirmAccount(id));
    constructor(input: (typeof task.confirmations)[number]["input"]) {
      this.input = input;
      task.confirmations.push(this);
    }
    projection() {
      return { confirmationId, state: "observed" };
    }
  }
  // </task-state>
  state.go = go;
  const ledger = createOperationLedger(() => state.ledger);
  const ports = scriptedChatgptPorts({
    configuration: () => configuration as never,
    chatGptRoute: () => state.route as never,
    connectorServing: () => state.connectorServing,
    chatGptE2eOrigin: () => state.e2eOrigin,
    desktopGoCore: () => state.core as never,
    goChatStartupProfile: () => state.profile as never,
    directChatStart: () => state.directChatStart,
    setDirectChatStart: (value) => {
      state.directChatStart = value;
      events.push(`setDirectChatStart:${value === null ? "null" : "value"}`);
    },
    goReadonlyConversation: () => state.goReadonlyConversation,
    setGoReadonlyConversation: (value) => {
      state.goReadonlyConversation = value;
      events.push(
        `setGoReadonlyConversation:${value === null ? "null" : "value"}`,
      );
    },
    pendingChatGptReadonlyTask: () => state.pendingReadonly,
    setPendingChatGptReadonlyTask: (value) => {
      state.pendingReadonly = value;
      events.push(
        `setPendingChatGptReadonlyTask:${value === null ? "null" : "value"}`,
      );
    },
    pendingChatGptAttachmentTask: () => state.pendingAttachment,
    setPendingChatGptAttachmentTask: (value) => {
      state.pendingAttachment = value;
      events.push(
        `setPendingChatGptAttachmentTask:${value === null ? "null" : "value"}`,
      );
    },
    recoverableChatGptTask: () => state.recoverable as never,
    setRecoverableChatGptTask: (value) => {
      state.recoverable = value;
      events.push(
        `setRecoverableChatGptTask:${value === null ? "null" : "value"}`,
      );
    },
    recoverableChatGptObservationPersisted: () => state.observationPersisted,
    setRecoverableChatGptObservationPersisted: (value) => {
      state.observationPersisted = value;
      events.push(`setRecoverableChatGptObservationPersisted:${value}`);
    },
    retainedConversation: {
      remove: () => state.record.remove(),
      refusal: () => state.record.refusal(),
      mark: () => state.record.mark(),
      holds: (mark) => state.record.holds(mark),
    },
    operationLedger: ledger,
    chatGptSignInGeneration: () => state.signInGeneration,
    setChatGptSignInGeneration: (value) => {
      state.signInGeneration = value;
      events.push(`setChatGptSignInGeneration:${value}`);
    },
    chatGptSignInOpenGeneration: () => state.signInOpenGeneration,
    setChatGptSignInOpenGeneration: (value) => {
      state.signInOpenGeneration = value;
      events.push(`setChatGptSignInOpenGeneration:${value}`);
    },
    setChatGptSignInOutcome: (value) => {
      state.signInOutcome = value;
      events.push("setChatGptSignInOutcome:null");
    },
    selectedTaskId: () => state.selectedTaskId,
    browserHomeSurfaceOpen: () => state.browserHome,
    setBrowserHomeSurfaceOpen: (value) => {
      state.browserHome = value;
      events.push(`setBrowserHomeSurfaceOpen:${value}`);
    },
    setSetupSignInCheck: (value) => {
      state.setupSignInCheck = value;
      events.push(`setSetupSignInCheck:${value === null ? "null" : "value"}`);
    },
    desktopAdmission: admission,
    chatGptSignInBlocked: {
      beginAttempt: () => {
        events.push("beginAttempt");
      },
    },
    liveTaskRoutes: state.liveRoutes as never,
    buildIdentity: { buildId: fixtureBuildId },
    activeDesktopIdentity: { chatGptPartition: "fixture-partition" },
    configurationFailure: failure,
    embeddedBrowserEnabled: () => state.embedded,
    applyLayout: () => {
      events.push("applyLayout");
    },
    chatGptConversationContinuity: () => "not_observed",
    chatGptConversationAdmissionFailure: () =>
      state.admissionFailure?.() ?? state.conversationFailure,
    chatGptJournalObservation: (result) => ({ journal: result }),
    captureChatStartupProfile: state.capture as never,
    ReadConversationClient:
      FakeClient as unknown as typeof ReadConversationClient,
    // <task-ports>
    readonlyAccountConfirmations: task.accountConfirmations as never,
    preparedTasks: createPreparedTasks(
      () => state.go,
      ledger,
      createCleanups(),
    ),
    retainChatGptConversation: async (state, finish) => {
      events.push(
        `retain:${state}:lane=${admission.occupied("chatgpt-task") ? "held" : "free"}`,
      );
      await task.retention;
      const kept = await finish(task.page);
      return kept?.status === "done" ? kept.value.continuity : "unavailable";
    },
    chatGptAppPreSubmitObservation: (code) =>
      code === "CHATGPT_APP_SELECTION_MISSING"
        ? { state: "authenticated", binding: "blocked" }
        : null,
    chatGptAttachmentTaskPreview: (pending) => ({
      kind: "chatgpt.attachment-task-preview",
      operationId: pending.operationId,
      attachments: pending.attachments.attachments.map(
        ({ stagedPath: _stagedPath, ...attachment }) => attachment,
      ),
      totalBytes: pending.attachments.attachments.reduce(
        (total, attachment) => total + attachment.bytes,
        0,
      ),
      expiresAt: pending.expiresAt,
    }),
    chatGptReadonlyTaskPreview: (pending) => ({
      kind: "chatgpt.readonly-task-preview",
      operationId: pending.operationId,
      workspaceId: pending.workspaceId,
      workspaceLabel: pending.workspaceLabel,
      relativePath: pending.relativePath,
      bytes: pending.bytes,
      contextCharacters: pending.contextCharacters,
      contextLimit: 24_000,
      contextTruncated: false,
      excludedPaths: pending.excludedPaths,
      expiresAt: pending.expiresAt,
    }),
    discardPreparedReadonlyTask: task.discardReadonly,
    readonlyAccountCurrent: (...args) => task.current(...args),
    selectedChatGptAttachmentPaths: async () => {
      events.push("select");
      task.select();
      return task.selected;
    },
    selectedWorkspaceFile: async () => {
      events.push("pick");
      task.pick();
      return task.readonlyFile;
    },
    workspaceReadFailure: (code) =>
      failure(
        code === "WORKSPACE_PATH_REFUSED"
          ? "WORKSPACE_PATH_REFUSED"
          : "WORKSPACE_READ_FAILED",
      ),
    ReadAccountConfirmation:
      FakeAccountConfirmation as unknown as typeof ReadAccountConfirmation,
    // </task-ports>
    AccountObservationConfirmation:
      FakeObservation as unknown as typeof AccountObservationConfirmation,
  });
  const handler = createConfigurationChatgpt(ports);
  return {
    events,
    admission,
    route,
    core,
    state,
    configuration,
    observations,
    clients,
    ports,
    failure,
    clientScript: state.clientScript,
    // <task-return>
    task,
    // </task-return>
    run: (value: object) => handler.configureAdmittedChatgpt(command(value)),
  };
}

type Scene = ReturnType<typeof scene>;

function directStart(s: Scene, extra: Partial<DirectChatStart> = {}) {
  const client = new (
    s.ports.ReadConversationClient as never as new (
      ...args: unknown[]
    ) => ReadConversationClient
  )();
  const start: DirectChatStart = {
    operationId,
    sessionId,
    core: s.core as never,
    client,
    confirmation: {
      confirm: async (id: string) => s.state.confirmationScript.confirm(id),
    } as never,
    inspection: Promise.resolve(s.failure("SETTINGS_UNAVAILABLE")),
    ...extra,
  };
  s.state.directChatStart = start;
  return start;
}

function activeConversation(
  s: Scene,
  extra: Partial<GoReadonlyConversation> = {},
) {
  const client = new (
    s.ports.ReadConversationClient as never as new (
      ...args: unknown[]
    ) => ReadConversationClient
  )();
  const active: GoReadonlyConversation = {
    pending: null,
    operationId,
    core: s.core as never,
    client,
    start: Promise.resolve(s.failure("SETTINGS_UNAVAILABLE")),
    ...extra,
  };
  s.state.goReadonlyConversation = active;
  return active;
}

describe("chatgpt.inspect-chat-account", () => {
  const inspect = { kind: "chatgpt.inspect-chat-account", operationId };

  it.each([
    ["route", (s: Scene) => (s.state.route = null)],
    ["core", (s: Scene) => (s.state.core = null)],
    ["profile", (s: Scene) => (s.state.profile = null)],
    ["settings", (s: Scene) => (s.state.snapshot = unavailable)],
  ])("refuses an unavailable %s before any other check", async (_name, set) => {
    const s = scene();
    set(s);
    s.state.directChatStart = {} as DirectChatStart;
    expect(failureOf(await s.run(inspect))).toBe("CHATGPT_ROUTE_UNAVAILABLE");
    expect(s.clients).toHaveLength(0);
    expect(s.state.capture).not.toHaveBeenCalled();
  });

  it.each([
    ["a retained inspection", (s: Scene) => directStart(s)],
    ["a readonly conversation", (s: Scene) => activeConversation(s)],
    [
      "a chat task admission",
      (s: Scene) => void s.admission.reserveAdmitted("chatgpt-task"),
    ],
    [
      "a pending readonly preview",
      (s: Scene) => (s.state.pendingReadonly = {} as never),
    ],
    [
      "a pending attachment preview",
      (s: Scene) => (s.state.pendingAttachment = {} as never),
    ],
    ["a recoverable task result", (s: Scene) => (s.state.recoverable = {})],
    [
      "an unknown ChatGPT outcome",
      (s: Scene) =>
        (s.state.snapshot = ready({ chatgpt: { outcomeUnknown: true } })),
    ],
    ["an installed update", (s: Scene) => void s.admission.enterUpdate()],
    ["a quit", (s: Scene) => s.admission.beginQuit()],
  ])("refuses while %s is present", async (_name, set) => {
    const s = scene();
    set(s);
    const built = s.clients.length;
    expect(failureOf(await s.run(inspect))).toBe("CHATGPT_TASK_IN_PROGRESS");
    expect(s.clients).toHaveLength(built);
    expect(s.state.capture).not.toHaveBeenCalled();
  });

  it.each([
    [
      "the profile capture throws",
      (s: Scene) =>
        s.state.capture.mockImplementation(() => {
          throw new Error("refused");
        }),
    ],
    [
      "no profile is captured",
      (s: Scene) => s.state.capture.mockReturnValue(null),
    ],
    [
      "the captured digest differs",
      (s: Scene) =>
        s.state.capture.mockReturnValue({
          snapshot: { configSHA256: "d".repeat(64) },
        }),
    ],
  ])("refuses when %s", async (_name, set) => {
    const s = scene();
    set(s);
    expect(failureOf(await s.run(inspect))).toBe("CHATGPT_ROUTE_UNAVAILABLE");
    expect(s.clients).toHaveLength(0);
    expect(s.state.directChatStart).toBeNull();
  });

  it("captures the current profile from the runtime state and retains one inspection", async () => {
    const s = scene();
    let retainedDuringInspection: DirectChatStart | null = null;
    let heldDuringInspection = false;
    s.state.confirmationScript.inspect = async () => {
      retainedDuringInspection = s.state.directChatStart;
      heldDuringInspection = s.admission.occupied("chatgpt-task");
      return { confirmationId, state: "observed" };
    };
    const result = await s.run(inspect);
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "chatgpt.chat-account-preview",
        operationId,
        confirmationId,
        state: "observed",
      },
    });
    const evidence = result.ok ? result.evidence : undefined;
    expect(evidence).toMatchObject({ sessionId: expect.any(String) });
    expect(s.state.capture).toHaveBeenCalledWith({
      environment: "dev",
      e2e: process.env.FAROL_E2E === "1",
      origin: "http://127.0.0.1:4100",
      tasks:
        s.state.snapshot.status === "ready" && s.state.snapshot.settings.tasks,
    });
    expect(s.clients).toHaveLength(1);
    expect(s.clients[0]!.args).toEqual([s.core.chat]);
    // The retained inspection is published before the confirmation runs, and
    // the chat lane is held only while it runs.
    expect(retainedDuringInspection).toBe(s.state.directChatStart);
    expect(heldDuringInspection).toBe(true);
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
    expect(s.state.directChatStart).toMatchObject({
      operationId,
      core: s.core,
      client: s.clients[0]!.client,
    });
    expect(await s.state.directChatStart!.inspection).toBe(result);
    expect(s.events.indexOf("setDirectChatStart:value")).toBeLessThan(
      s.events.indexOf("observation.inspect"),
    );
  });

  it("commits through the retained start only while the inspection is current", async () => {
    const s = scene();
    await s.run(inspect);
    const input = s.observations[0]!.input;
    expect(input.current()).toBe(true);
    // No start was retained yet: the commit port refuses before any request.
    expect(() =>
      input.commit({ confirmedPrincipalKey: "key", observation: {} }),
    ).toThrow(
      expect.objectContaining({
        state: "refused",
        code: "CHATGPT_ACCOUNT_CONFIRMATION_INVALID",
      }),
    );
    expect(s.clientScript.startAuthorized).not.toHaveBeenCalled();
    s.state.directChatStart!.start = {
      command: command({
        kind: "chatgpt.start-conversation",
        operationId,
        confirmationId,
        prompt: "hello",
      }) as never,
      promise: Promise.resolve(s.failure("SETTINGS_UNAVAILABLE")),
    };
    await input.commit({
      confirmedPrincipalKey: "principal",
      observation: { account: true },
    });
    expect(s.clientScript.startAuthorized).toHaveBeenCalledTimes(1);
    expect(s.clientScript.startAuthorized.mock.calls[0]![0]).toMatchObject({
      prompt: "hello",
      policy: { policy: true },
      profiles: [{ profile: true }],
      requested: {},
      confirmedPrincipalKey: "principal",
      observation: { account: true },
    });
    expect(
      (
        s.clientScript.startAuthorized.mock.calls[0]![0] as {
          sessionId: string;
        }
      ).sessionId,
    ).toBe(s.state.directChatStart!.sessionId);
  });

  it.each([
    [
      "the settings revision moves",
      (s: Scene) => (s.state.snapshot = ready({ revision: 9 })),
    ],
    [
      "settings become unavailable",
      (s: Scene) => (s.state.snapshot = unavailable),
    ],
    [
      "the outcome becomes unknown",
      (s: Scene) =>
        (s.state.snapshot = ready({ chatgpt: { outcomeUnknown: true } })),
    ],
    [
      "another inspection replaces it",
      (s: Scene) =>
        (s.state.directChatStart = {
          ...s.state.directChatStart!,
          operationId: uuid(77),
        }),
    ],
    ["the Go core is replaced", (s: Scene) => (s.state.core = {})],
    ["the route is replaced", (s: Scene) => (s.state.route = {})],
    ["the startup profile is replaced", (s: Scene) => (s.state.profile = {})],
    ["an update is admitted", (s: Scene) => void s.admission.enterUpdate()],
    ["the application quits", (s: Scene) => s.admission.beginQuit()],
  ])("stops being current when %s", async (_name, change) => {
    const s = scene();
    await s.run(inspect);
    const input = s.observations[0]!.input;
    expect(input.current()).toBe(true);
    change(s);
    expect(input.current()).toBe(false);
  });

  it.each([
    [
      "a refused confirmation",
      new BridgeError("refused", "CHATGPT_ACCOUNT_UNAVAILABLE"),
      "CHATGPT_ACCOUNT_CONFIRMATION_INVALID",
    ],
    [
      "an unknown bridge outcome",
      new BridgeError("unknown", "lost"),
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    ],
    ["a plain failure", new Error("boom"), "CHATGPT_CONVERSATION_UNCONFIRMED"],
  ])("classifies %s and releases the chat lane", async (_name, error, code) => {
    const s = scene();
    s.state.confirmationScript.inspect = async () => {
      throw error;
    };
    expect(failureOf(await s.run(inspect))).toBe(code);
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });
});

describe("chatgpt.start-conversation", () => {
  const start = {
    kind: "chatgpt.start-conversation",
    operationId,
    confirmationId,
    prompt: "hello",
  };
  const refusals: [string, (s: Scene) => void][] = [
    ["no retained inspection", (s) => (s.state.directChatStart = null)],
    ["another operation", (s) => directStart(s, { operationId: uuid(77) })],
    [
      "a start already retained",
      (s) =>
        directStart(s, {
          start: {
            command: command(start) as never,
            promise: Promise.resolve(s.failure("SETTINGS_UNAVAILABLE")),
          },
        }),
    ],
    [
      "an active readonly conversation",
      (s) => {
        directStart(s);
        activeConversation(s);
      },
    ],
    [
      "a chat task admission",
      (s) => {
        directStart(s);
        s.admission.reserveAdmitted("chatgpt-task");
      },
    ],
    [
      "a replaced Go core",
      (s) => {
        directStart(s);
        s.state.core = {};
      },
    ],
  ];

  it.each(refusals)("refuses with %s", async (_name, set) => {
    const s = scene();
    if (_name === "no retained inspection") set(s);
    else if (_name === "another operation") set(s);
    else set(s);
    expect(failureOf(await s.run(start))).toBe("CHATGPT_CONVERSATION_REFUSED");
    expect(s.events).toEqual([]);
  });

  it("pins the readonly conversation before any await and confirms the captured command", async () => {
    const s = scene();
    const pending = directStart(s);
    const confirm = vi.fn(async (_id: string): Promise<unknown> =>
      projection(),
    );
    s.state.confirmationScript.confirm = confirm;
    const original = { ...start };
    const running = s.run(original);
    // Published before the first await: a repeated IPC cannot start another.
    expect(pending.start).toBeDefined();
    expect(s.state.goReadonlyConversation).toMatchObject({
      pending: null,
      operationId,
      core: s.core,
      client: pending.client,
      start: pending.start!.promise,
    });
    original.confirmationId = uuid(88);
    original.prompt = "changed";
    expect(pending.start!.command).toMatchObject({
      confirmationId,
      prompt: "hello",
    });
    const result = await running;
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "chatgpt.readonly-conversation",
        operationId,
        handleId,
      },
    });
    expect(confirm).toHaveBeenCalledExactlyOnceWith(confirmationId);
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("holds the chat lane while the confirmation runs", async () => {
    const s = scene();
    directStart(s);
    let held = false;
    s.state.confirmationScript.confirm = async () => {
      held = s.admission.occupied("chatgpt-task");
      return projection();
    };
    await s.run(start);
    expect(held).toBe(true);
  });

  it.each([
    [
      "a refused confirmation",
      new BridgeError("refused", "CHATGPT_ACCOUNT_CONFIRMATION_INVALID"),
      "CHATGPT_CONVERSATION_REFUSED",
    ],
    [
      "an unknown outcome",
      new BridgeError("unknown", "lost"),
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    ],
    ["a plain failure", new Error("boom"), "CHATGPT_CONVERSATION_UNCONFIRMED"],
  ])(
    "classifies %s, releases the lane and keeps the attempt pinned",
    async (_name, error, code) => {
      const s = scene();
      directStart(s);
      s.state.confirmationScript.confirm = async () => {
        throw error;
      };
      expect(failureOf(await s.run(start))).toBe(code);
      expect(s.admission.occupied("chatgpt-task")).toBe(false);
      // The attempt is never retried or unpinned: a second start is refused.
      expect(failureOf(await s.run(start))).toBe(
        "CHATGPT_CONVERSATION_REFUSED",
      );
    },
  );
});

describe("chatgpt readonly conversation commands", () => {
  const observe = {
    kind: "chatgpt.observe-readonly-conversation",
    operationId,
    handleId,
    cursor: "3",
  };
  const acknowledge = {
    kind: "chatgpt.ack-readonly-conversation",
    operationId,
    handleId,
    resultId: uuid(5),
    cursor: "4",
  };
  const follow = {
    kind: "chatgpt.follow-readonly-conversation",
    operationId,
    handleId,
    prompt: "more",
  };

  it.each([observe, acknowledge, follow])(
    "refuses $kind without a matching active conversation",
    async (value) => {
      const s = scene();
      expect(failureOf(await s.run(value))).toBe(
        "CHATGPT_CONVERSATION_REFUSED",
      );
      activeConversation(s, { operationId: uuid(77) });
      expect(failureOf(await s.run(value))).toBe(
        "CHATGPT_CONVERSATION_REFUSED",
      );
      activeConversation(s);
      s.state.core = {};
      expect(failureOf(await s.run(value))).toBe(
        "CHATGPT_CONVERSATION_REFUSED",
      );
      expect(s.clientScript.follow).not.toHaveBeenCalled();
      expect(s.clientScript.progress).not.toHaveBeenCalled();
      expect(s.clientScript.acknowledge).not.toHaveBeenCalled();
    },
  );

  it("follows through the original client", async () => {
    const s = scene();
    activeConversation(s);
    const result = await s.run(follow);
    expect(s.clientScript.follow).toHaveBeenCalledExactlyOnceWith(
      handleId,
      "more",
    );
    expect(result).toMatchObject({
      ok: true,
      evidence: { kind: "chatgpt.readonly-conversation", cursor: "2" },
    });
  });

  it("observes progress from the cursor", async () => {
    const s = scene();
    activeConversation(s);
    const result = await s.run(observe);
    expect(s.clientScript.progress).toHaveBeenCalledExactlyOnceWith(
      handleId,
      "3",
    );
    expect(result).toMatchObject({ ok: true, evidence: { cursor: "3" } });
  });

  it("acknowledges the result before reading the snapshot", async () => {
    const s = scene();
    activeConversation(s);
    const order: string[] = [];
    s.clientScript.acknowledge.mockImplementation(async () => {
      order.push("acknowledge");
    });
    s.clientScript.snapshot.mockImplementation(async () => {
      order.push("snapshot");
      return projection("4");
    });
    const result = await s.run(acknowledge);
    expect(order).toEqual(["acknowledge", "snapshot"]);
    expect(s.clientScript.acknowledge).toHaveBeenCalledWith(handleId, uuid(5));
    expect(s.clientScript.snapshot).toHaveBeenCalledWith(handleId, "4");
    expect(result).toMatchObject({ ok: true, evidence: { cursor: "4" } });
  });

  it("does not read a snapshot after a failed acknowledgement", async () => {
    const s = scene();
    activeConversation(s);
    s.clientScript.acknowledge.mockRejectedValue(
      new BridgeError("unknown", "lost"),
    );
    expect(failureOf(await s.run(acknowledge))).toBe(
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    );
    expect(s.clientScript.snapshot).not.toHaveBeenCalled();
  });

  it.each([
    [
      "a refused bridge call",
      new BridgeError("refused", "x"),
      "CHATGPT_CONVERSATION_REFUSED",
    ],
    [
      "an unknown bridge call",
      new BridgeError("unknown", "x"),
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    ],
    ["a plain failure", new Error("x"), "CHATGPT_CONVERSATION_UNCONFIRMED"],
  ])("classifies %s", async (_name, error, code) => {
    const s = scene();
    activeConversation(s);
    s.clientScript.progress.mockRejectedValue(error);
    expect(failureOf(await s.run(observe))).toBe(code);
  });

  it("treats a malformed projection as an unconfirmed outcome", async () => {
    const s = scene();
    activeConversation(s);
    s.clientScript.progress.mockResolvedValue({
      ...projection(),
      frames: [{ sequence: "1", kind: "response.output_text.delta", data: {} }],
    } as never);
    expect(failureOf(await s.run(observe))).toBe(
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    );
  });
});

describe("chatgpt.recover-task-result", () => {
  it.each([[null], [{ operationId, kind: "readonly", result: null }]])(
    "refuses without a retained result",
    async (retained) => {
      const s = scene();
      s.state.recoverable = retained;
      expect(
        failureOf(await s.run({ kind: "chatgpt.recover-task-result" })),
      ).toBe("CHATGPT_TASK_RESULT_NOT_FOUND");
    },
  );

  it("redelivers the retained result and requires an acknowledgement", async () => {
    const s = scene();
    s.state.recoverable = {
      operationId,
      kind: "attachment",
      result: {
        state: "completed",
        code: null,
        deltaCount: 1,
        observedCharacters: 2,
        attachmentCount: 1,
        totalBytes: 3,
        stagingCleanup: "removed",
      },
    };
    expect(await s.run({ kind: "chatgpt.recover-task-result" })).toMatchObject({
      ok: true,
      evidence: {
        kind: "chatgpt.task-recovery",
        operationId,
        taskKind: "attachment",
        state: "completed",
        conversationContinuity: "not_observed",
        redelivered: true,
        deliveryAckRequired: true,
      },
    });
    // Reading never consumes the retained result.
    expect(s.state.recoverable).not.toBeNull();
  });
});

describe("chatgpt.reset-conversation", () => {
  const reset = { kind: "chatgpt.reset-conversation" };

  it("refuses an occupied chat lane before a pending preview", async () => {
    const s = scene();
    s.admission.reserveAdmitted("chatgpt-task");
    s.state.pendingReadonly = {} as never;
    expect(failureOf(await s.run(reset))).toBe("CHATGPT_TASK_IN_PROGRESS");
  });

  it.each([
    ["readonly", (s: Scene) => (s.state.pendingReadonly = {} as never)],
    ["attachment", (s: Scene) => (s.state.pendingAttachment = {} as never)],
  ])("refuses a pending %s preview", async (_name, set) => {
    const s = scene();
    set(s);
    expect(failureOf(await s.run(reset))).toBe("CHATGPT_TASK_PREVIEW_PENDING");
  });

  it("refuses an unknown ChatGPT outcome", async () => {
    const s = scene();
    s.state.snapshot = ready({ chatgpt: { outcomeUnknown: true } });
    expect(failureOf(await s.run(reset))).toBe("CHATGPT_TASK_REQUIRES_REVIEW");
  });

  it.each([
    [
      "record Go did not prove gone",
      (s: Scene) => void s.state.removeRecord.mockResolvedValue(null),
    ],
    ["route", (s: Scene) => void (s.state.route = null)],
  ])("refuses a missing %s and keeps the page", async (_name, set) => {
    const s = scene();
    set(s);
    expect(failureOf(await s.run(reset))).toBe(
      "CHATGPT_CONVERSATION_STATE_FAILED",
    );
    expect(s.events).not.toContain("route.resetConversation");
  });

  it("proceeds past the review check when settings are unavailable", async () => {
    const s = scene();
    s.state.snapshot = unavailable;
    expect(failureOf(await s.run(reset))).toBeNull();
  });

  it("removes the record, then leaves the page", async () => {
    const s = scene();
    s.state.removeRecord.mockImplementation(async () => {
      s.events.push("record.remove");
      return { dismissed: null };
    });
    expect(await s.run(reset)).toMatchObject({
      ok: true,
      evidence: { kind: "chatgpt.conversation-reset", state: "new" },
    });
    expect(s.events).toEqual(["record.remove", "route.resetConversation"]);
  });

  // A finished task nobody acknowledged, as the desktop holds it.
  const waiting = () => ({
    operationId,
    kind: "readonly",
    result: { state: "completed", code: null },
  });
  const inspect = { kind: "chatgpt.inspect-chat-account", operationId };
  const recover = { kind: "chatgpt.recover-task-result" };

  it("forgets the result the reset dismissed, before the page is reset", async () => {
    const s = scene();
    s.state.recoverable = waiting();
    s.state.observationPersisted = true;
    s.state.removeRecord.mockResolvedValue({ dismissed: operationId });
    const deep = await deepFixture();
    deep.state.recoverableTask = s.state.recoverable as never;
    expect(await deep.run()).toMatchObject({
      error: "CHATGPT_TASK_RESULT_UNREAD",
    });
    expect(failureOf(await s.run(inspect))).toBe("CHATGPT_TASK_IN_PROGRESS");

    s.route.resetConversation.mockImplementation(() => {
      expect(s.state.recoverable).toBeNull();
      expect(s.state.observationPersisted).toBe(false);
      s.events.push("route.resetConversation");
    });
    expect(failureOf(await s.run(reset))).toBeNull();
    expect(s.events).toContain("route.resetConversation");

    expect(failureOf(await s.run(recover))).toBe(
      "CHATGPT_TASK_RESULT_NOT_FOUND",
    );
    expect(failureOf(await s.run(inspect))).toBeNull();
    deep.state.recoverableTask = s.state.recoverable as never;
    expect(await deep.run()).toMatchObject({ ok: true });
  });

  it.each([
    ["the reset dismissed another", { dismissed: uuid(41) }],
    ["the reset dismissed none", { dismissed: null }],
    ["the reset was not proven", null],
  ])("keeps a waiting result when %s", async (_name, removal) => {
    const s = scene();
    const held = waiting();
    s.state.recoverable = held;
    s.state.observationPersisted = true;
    s.state.removeRecord.mockResolvedValue(removal);
    await s.run(reset);
    expect(s.state.recoverable).toBe(held);
    expect(s.state.observationPersisted).toBe(true);
  });

  it("reports a failing route reset as a state failure after the record was removed", async () => {
    const s = scene();
    s.route.resetConversation.mockImplementation(() => {
      throw new Error("route");
    });
    expect(failureOf(await s.run(reset))).toBe(
      "CHATGPT_CONVERSATION_STATE_FAILED",
    );
    expect(s.state.removeRecord).toHaveBeenCalledTimes(1);
  });
});

describe("chatgpt.ack-task-result", () => {
  const ack = { kind: "chatgpt.ack-task-result", operationId };
  const retained = (extra: object = {}) => ({
    operationId,
    result: { state: "completed", code: null },
    ...extra,
  });

  it("refuses without a Go core", async () => {
    const s = scene();
    s.state.ledger = null;
    s.state.recoverable = retained();
    expect(failureOf(await s.run(ack))).toBe("CHATGPT_TASK_JOURNAL_FAILED");
    expect(s.state.recoverable).not.toBeNull();
  });

  it("records the retained observation once before acknowledging delivery", async () => {
    const s = scene();
    s.state.recoverable = retained();
    expect(await s.run(ack)).toMatchObject({ ok: true });
    expect(s.events).toEqual([
      `recordChatGptObservation:${JSON.stringify({ journal: { state: "completed", code: null } })}`,
      "setRecoverableChatGptObservationPersisted:true",
      `ledger.acknowledge:${operationId}`,
      "setRecoverableChatGptTask:null",
      "setRecoverableChatGptObservationPersisted:false",
    ]);
    expect(s.state.recoverable).toBeNull();
    expect(s.state.observationPersisted).toBe(false);
  });

  it("returns a failed observation record without acknowledging", async () => {
    const s = scene();
    s.state.recoverable = retained();
    s.configuration.recordChatGptObservation.mockResolvedValue({
      ok: false,
      error: "SETTINGS_WRITE_FAILED",
      snapshot: s.state.snapshot,
    } as never);
    expect(failureOf(await s.run(ack))).toBe("SETTINGS_WRITE_FAILED");
    expect(s.state.ledger!.acknowledge).not.toHaveBeenCalled();
    expect(s.state.observationPersisted).toBe(false);
    expect(s.state.recoverable).not.toBeNull();
  });

  it.each([
    ["the observation is already persisted", { observationPersisted: true }],
    [
      "the retained result is absent",
      { recoverable: retained({ result: null }) },
    ],
    [
      "another operation is retained",
      { recoverable: retained({ operationId: uuid(77) }) },
    ],
  ])("does not record again when %s", async (_name, patch) => {
    const s = scene();
    s.state.recoverable = retained();
    Object.assign(s.state, patch);
    await s.run(ack);
    expect(s.configuration.recordChatGptObservation).not.toHaveBeenCalled();
    expect(s.state.ledger!.acknowledge).toHaveBeenCalledWith(null, operationId);
  });

  it.each([
    ["refused", refused(), "CHATGPT_TASK_JOURNAL_FAILED"],
    ["unanswered", unanswered, "CHATGPT_CONVERSATION_UNCONFIRMED"],
  ])(
    "keeps the retained task when the acknowledgement is %s",
    async (_name, answer, code) => {
      const s = scene();
      s.state.recoverable = retained();
      s.state.ledger!.acknowledge.mockResolvedValue(answer);
      expect(failureOf(await s.run(ack))).toBe(code);
      expect(s.state.recoverable).not.toBeNull();
      expect(s.state.observationPersisted).toBe(true);
    },
  );

  it("keeps a different retained task after acknowledging another operation", async () => {
    const s = scene();
    s.state.recoverable = retained({ operationId: uuid(77) });
    s.state.observationPersisted = true;
    expect(await s.run(ack)).toMatchObject({ ok: true });
    expect(s.state.recoverable).not.toBeNull();
    expect(s.state.observationPersisted).toBe(true);
  });
});

describe("chatgpt.open-sign-in", () => {
  const open = { kind: "chatgpt.open-sign-in" };

  it("refuses without a route before beginning an attempt", async () => {
    const s = scene();
    s.state.route = null;
    expect(failureOf(await s.run(open))).toBe("CHATGPT_ROUTE_UNAVAILABLE");
    expect(s.events).toEqual([]);
  });

  it("begins one attempt, then opens the sign-in window and marks Setup visited", async () => {
    const s = scene();
    s.state.signInGeneration = 4;
    expect(await s.run(open)).toMatchObject({ ok: true });
    expect(s.events).toEqual([
      "beginAttempt",
      "setChatGptSignInOutcome:null",
      "setChatGptSignInGeneration:5",
      "setChatGptSignInOpenGeneration:5",
      "applyLayout",
      "route.openForSignIn:Fixture sign-in",
      "markSetupVisited:chatgpt",
    ]);
    expect(s.state.signInOutcome).toBeNull();
  });

  it("leaves the layout alone without an embedded browser", async () => {
    const s = scene();
    s.state.embedded = false;
    await s.run(open);
    expect(s.events).not.toContain("applyLayout");
  });

  it.each([
    ["reports unreachable", async () => ({ status: "unreachable" })],
    [
      "throws",
      async (): Promise<{ status: string }> => {
        throw new Error("lost");
      },
    ],
  ])(
    "records an unreachable observation when the route %s",
    async (_name, opened) => {
      const s = scene();
      s.route.openForSignIn.mockImplementation(opened);
      expect(await s.run(open)).toMatchObject({
        ok: true,
        evidence: {
          kind: "chatgpt.readiness",
          state: "unreachable",
          code: "CHATGPT_PAGE_UNREACHABLE",
        },
      });
      expect(
        s.configuration.recordChatGptObservation,
      ).toHaveBeenCalledExactlyOnceWith({
        state: "unreachable",
      });
      expect(s.configuration.markSetupVisited).not.toHaveBeenCalled();
    },
  );

  it("adds no readiness evidence when the failed open has another status", async () => {
    const s = scene();
    s.route.openForSignIn.mockResolvedValue({ status: "blocked" });
    const result = await s.run(open);
    expect(result).toMatchObject({ ok: true });
    expect(result.ok ? result.evidence : undefined).toBeUndefined();
    expect(s.configuration.recordChatGptObservation).toHaveBeenCalledWith({
      state: "unreachable",
    });
  });
});

describe("chatgpt.observe-sign-in", () => {
  const observationId = uuid(6);
  const observe = {
    kind: "chatgpt.observe-sign-in",
    observationId,
    buildId: fixtureBuildId,
  };
  const unknown = {
    ok: true,
    evidence: {
      kind: "chatgpt.sign-in-status",
      observationId,
      buildId: fixtureBuildId,
      state: "unknown",
      binding: null,
    },
  };

  it("discloses the current status without opening, fetching an account or writing Settings", async () => {
    const s = scene();
    expect(await s.run(observe)).toMatchObject({
      ok: true,
      evidence: {
        kind: "chatgpt.sign-in-status",
        observationId,
        buildId: fixtureBuildId,
        state: "authenticated",
        binding: { documentGeneration: 7, sequence: 2 },
      },
    });
    expect(s.route.observeSignInStatus).toHaveBeenCalledTimes(1);
    expect(s.route.open).not.toHaveBeenCalled();
    expect(s.route.observeAccount).not.toHaveBeenCalled();
    expect(s.configuration.recordChatGptObservation).not.toHaveBeenCalled();
  });

  it("observes no substitute without a route", async () => {
    const s = scene();
    const original = s.route;
    s.state.route = null;
    expect(await s.run(observe)).toMatchObject(unknown);
    expect(original.observeSignInStatus).not.toHaveBeenCalled();
  });

  it("observes nothing for another build", async () => {
    const s = scene();
    expect(await s.run({ ...observe, buildId: "4".repeat(64) })).toMatchObject({
      ok: true,
      evidence: { state: "unknown", binding: null },
    });
    expect(s.route.observeSignInStatus).not.toHaveBeenCalled();
  });

  it.each([
    ["the application quits", (s: Scene) => s.admission.beginQuit()],
    ["an update is admitted", (s: Scene) => void s.admission.enterUpdate()],
    ["the route is replaced", (s: Scene) => (s.state.route = { ...s.route })],
    [
      "the document changed",
      (s: Scene) => s.route.isCurrentSignInStatus.mockReturnValue(false),
    ],
    [
      "the currency check throws",
      (s: Scene) =>
        s.route.isCurrentSignInStatus.mockImplementation(() => {
          throw new Error("lost");
        }),
    ],
  ])(
    "does not disclose a late positive answer after %s",
    async (_name, lose) => {
      const s = scene();
      let settle!: (value: unknown) => void;
      s.route.observeSignInStatus.mockReturnValue(
        new Promise((resolve) => {
          settle = resolve;
        }) as never,
      );
      const running = s.run(observe);
      lose(s);
      settle({
        state: "authenticated",
        binding: { documentGeneration: 7, sequence: 2 },
      });
      expect(await running).toMatchObject(unknown);
    },
  );

  it("classifies a failed route read without exposing its detail", async () => {
    const s = scene();
    s.route.observeSignInStatus.mockRejectedValue(new Error("private-detail"));
    const result = await s.run(observe);
    expect(result).toMatchObject(unknown);
    expect(JSON.stringify(result)).not.toContain("private-detail");
  });
});

describe("chatgpt.present-browser", () => {
  const present = { kind: "chatgpt.present-browser" };

  it.each([
    [
      "the embedded browser is disabled",
      (s: Scene) => (s.state.embedded = false),
    ],
    ["the route is missing", (s: Scene) => (s.state.route = null)],
  ])("refuses when %s without touching the layout", async (_name, set) => {
    const s = scene();
    set(s);
    expect(failureOf(await s.run(present))).toBe("CHATGPT_ROUTE_UNAVAILABLE");
    expect(s.events).toEqual([]);
  });

  it("applies the layout, then refuses an occupied chat lane", async () => {
    const s = scene();
    s.admission.reserveAdmitted("chatgpt-task");
    expect(failureOf(await s.run(present))).toBe("CHATGPT_TASK_IN_PROGRESS");
    expect(s.events).toEqual(["applyLayout"]);
  });

  it.each([
    ["an open sign-in", (s: Scene) => (s.state.signInOpenGeneration = 4)],
    [
      "a selected task",
      (s: Scene) => (s.state.selectedTaskId = "retained-task"),
    ],
  ])("reveals %s without opening another route", async (_name, set) => {
    const s = scene();
    set(s);
    expect(await s.run(present)).toMatchObject({ ok: true });
    expect(s.route.open).not.toHaveBeenCalled();
    expect(s.route.retryFailedOpen).not.toHaveBeenCalled();
    expect(s.state.browserHome).toBe(false);
  });

  it("opens once through the existing route and never retries", async () => {
    const s = scene();
    expect(await s.run(present)).toMatchObject({ ok: true });
    expect(s.events).toEqual(["applyLayout", "route.open", "applyLayout"]);
    expect(s.route.retryFailedOpen).not.toHaveBeenCalled();
    expect(s.state.browserHome).toBe(false);
  });

  it.each([
    ["unreachable", async () => ({ status: "unreachable" })],
    [
      "a thrown error",
      async (): Promise<{ status: string }> => {
        throw new Error("lost");
      },
    ],
  ])("keeps a failed open truthful for %s", async (_name, opened) => {
    const s = scene();
    s.route.open.mockImplementation(opened);
    expect(failureOf(await s.run(present))).toBe("CHATGPT_PAGE_UNREACHABLE");
    expect(s.events).toEqual(["applyLayout", "applyLayout"]);
    expect(s.route.open).toHaveBeenCalledTimes(1);
    expect(s.route.retryFailedOpen).not.toHaveBeenCalled();
  });
});

describe("chatgpt.open-browser", () => {
  const openBrowser = { kind: "chatgpt.open-browser" };

  it.each([
    [
      "the embedded browser is disabled",
      (s: Scene) => (s.state.embedded = false),
    ],
    ["the route is missing", (s: Scene) => (s.state.route = null)],
  ])("refuses when %s", async (_name, set) => {
    const s = scene();
    set(s);
    expect(failureOf(await s.run(openBrowser))).toBe(
      "CHATGPT_ROUTE_UNAVAILABLE",
    );
    expect(s.events).toEqual([]);
  });

  it("refuses an open sign-in before checking the lanes", async () => {
    const s = scene();
    s.state.signInOpenGeneration = 2;
    s.admission.reserveAdmitted("chatgpt-task");
    expect(failureOf(await s.run(openBrowser))).toBe(
      "CHATGPT_SIGN_IN_IN_PROGRESS",
    );
    expect(s.events).toEqual([]);
  });

  it.each(["chatgpt-task", "connector-task"] as const)(
    "refuses a %s admission",
    async (kind) => {
      const s = scene();
      s.admission.reserveAdmitted(kind);
      expect(failureOf(await s.run(openBrowser))).toBe(
        "CHATGPT_TASK_IN_PROGRESS",
      );
      expect(s.events).toEqual([]);
    },
  );

  it("selects the home surface, applies the layout and retries only the failed open once", async () => {
    const s = scene();
    expect(await s.run(openBrowser)).toMatchObject({ ok: true });
    expect(s.events).toEqual([
      "setBrowserHomeSurfaceOpen:true",
      "applyLayout",
      "route.retryFailedOpen",
    ]);
    expect(s.route.open).not.toHaveBeenCalled();
  });

  it.each([
    ["unreachable", async () => ({ status: "unreachable" })],
    [
      "a thrown error",
      async (): Promise<{ status: string }> => {
        throw new Error("lost");
      },
    ],
  ])(
    "keeps the home surface and reapplies the layout when the open is %s",
    async (_name, opened) => {
      const s = scene();
      s.route.retryFailedOpen.mockImplementation(opened);
      expect(failureOf(await s.run(openBrowser))).toBe(
        "CHATGPT_PAGE_UNREACHABLE",
      );
      expect(s.state.browserHome).toBe(true);
      expect(s.events).toEqual([
        "setBrowserHomeSurfaceOpen:true",
        "applyLayout",
        "applyLayout",
      ]);
      expect(s.route.retryFailedOpen).toHaveBeenCalledTimes(1);
    },
  );
});

describe("chatgpt.toggle-sidebar", () => {
  const toggle = { kind: "chatgpt.toggle-sidebar" };

  it("toggles the home route while the home surface is open without a selected task", async () => {
    const s = scene();
    s.state.browserHome = true;
    const task = { toggleSidebar: vi.fn(async () => true) };
    s.state.liveRoutes.set("", task);
    expect(await s.run(toggle)).toMatchObject({ ok: true });
    expect(s.route.toggleSidebar).toHaveBeenCalledTimes(1);
    expect(task.toggleSidebar).not.toHaveBeenCalled();
  });

  it.each([
    [
      "the home surface is closed",
      { browserHome: false, selectedTaskId: "task-1" },
    ],
    ["a task is selected", { browserHome: true, selectedTaskId: "task-1" }],
  ])("toggles the selected task route when %s", async (_name, patch) => {
    const s = scene();
    Object.assign(s.state, patch);
    const task = { toggleSidebar: vi.fn(async () => true) };
    s.state.liveRoutes.set("task-1", task);
    expect(await s.run(toggle)).toMatchObject({ ok: true });
    expect(task.toggleSidebar).toHaveBeenCalledTimes(1);
    expect(s.route.toggleSidebar).not.toHaveBeenCalled();
  });

  it.each([
    [
      "the embedded browser is disabled",
      (s: Scene) => (s.state.embedded = false),
    ],
    [
      "the visible route is missing",
      (s: Scene) => (s.state.selectedTaskId = "absent"),
    ],
  ])("refuses when %s", async (_name, set) => {
    const s = scene();
    s.state.browserHome = false;
    set(s);
    expect(failureOf(await s.run(toggle))).toBe("CHATGPT_ROUTE_UNAVAILABLE");
  });

  it("reports an unreachable page when the toggle fails", async () => {
    const s = scene();
    s.state.browserHome = true;
    s.route.toggleSidebar.mockResolvedValue(false);
    expect(failureOf(await s.run(toggle))).toBe("CHATGPT_PAGE_UNREACHABLE");
  });
});

describe("chatgpt.verify", () => {
  const verify = { kind: "chatgpt.verify" };
  const authenticated = {
    state: "authenticated",
    profile: "chatgpt.app-partition/1",
    runtimeGeneration: `fixture-partition:${fixtureBuildId}`,
    buildId: fixtureBuildId,
    protocol: "chatgpt-page-readiness/1",
  };

  it("clears the Setup sign-in check even when the route is missing", async () => {
    const s = scene();
    s.state.route = null;
    s.state.setupSignInCheck = { stale: true };
    expect(failureOf(await s.run(verify))).toBe("CHATGPT_ROUTE_UNAVAILABLE");
    expect(s.state.setupSignInCheck).toBeNull();
  });

  it("records the bound authenticated observation, then retains the current sign-in binding", async () => {
    const s = scene();
    const result = await s.run(verify);
    expect(result).toMatchObject({
      ok: true,
      evidence: { kind: "chatgpt.readiness", state: "authenticated" },
    });
    expect(
      s.configuration.recordChatGptObservation,
    ).toHaveBeenCalledExactlyOnceWith(authenticated);
    expect(s.route.observeSignInStatus).toHaveBeenCalledTimes(1);
    expect(s.state.setupSignInCheck).toEqual({
      buildId: fixtureBuildId,
      binding: { documentGeneration: 7, sequence: 2 },
    });
  });

  it.each([
    [
      "the route was replaced",
      (s: Scene) =>
        s.route.observeSignInStatus.mockImplementation(async () => {
          s.state.route = {};
          return {
            state: "authenticated",
            binding: { documentGeneration: 7, sequence: 2 },
          };
        }),
    ],
    [
      "the status is not current",
      (s: Scene) => s.route.isCurrentSignInStatus.mockReturnValue(false),
    ],
    [
      "the status is signed out",
      (s: Scene) =>
        s.route.observeSignInStatus.mockResolvedValue({
          state: "signed_out",
          binding: null,
        }),
    ],
    [
      "there is no binding",
      (s: Scene) =>
        s.route.observeSignInStatus.mockResolvedValue({
          state: "authenticated",
          binding: null,
        }),
    ],
  ])("keeps no sign-in check when %s", async (_name, set) => {
    const s = scene();
    set(s);
    expect(await s.run(verify)).toMatchObject({ ok: true });
    expect(s.state.setupSignInCheck).toBeNull();
  });

  it.each(["signed_out", "unreachable", "unsupported"])(
    "records only the %s state and observes nothing else",
    async (state) => {
      const s = scene();
      s.route.observe.mockResolvedValue({ state, code: null });
      expect(await s.run(verify)).toMatchObject({
        ok: true,
        evidence: { kind: "chatgpt.readiness", state },
      });
      expect(
        s.configuration.recordChatGptObservation,
      ).toHaveBeenCalledExactlyOnceWith({ state });
      expect(s.route.observeSignInStatus).not.toHaveBeenCalled();
    },
  );

  // Characterization: a failed record cannot carry the readiness evidence, so
  // the result schema rejects the reply. The handler still observes nothing
  // further and keeps no sign-in check.
  it("rejects a failed record without a second observation", async () => {
    const s = scene();
    s.configuration.recordChatGptObservation.mockResolvedValue({
      ok: false,
      error: "SETTINGS_WRITE_FAILED",
      snapshot: s.state.snapshot,
    } as never);
    await expect(s.run(verify)).rejects.toMatchObject({ name: "ZodError" });
    expect(s.route.observeSignInStatus).not.toHaveBeenCalled();
    expect(s.state.setupSignInCheck).toBeNull();
  });
});

describe("chatgpt return commands", () => {
  it.each(["chatgpt.sign-in-return", "chatgpt.verification-return"])(
    "%s changes nothing without an embedded browser",
    async (kind) => {
      const s = scene();
      s.state.embedded = false;
      s.state.signInOpenGeneration = 4;
      expect(await s.run({ kind })).toMatchObject({ ok: true });
      expect(s.state.signInOpenGeneration).toBe(4);
      expect(s.route.returnFromSignIn).not.toHaveBeenCalled();
    },
  );

  it.each(["chatgpt.sign-in-return", "chatgpt.verification-return"])(
    "%s ends the observation without retiring the generation twice",
    async (kind) => {
      const s = scene();
      s.state.signInOpenGeneration = 4;
      expect(await s.run({ kind })).toMatchObject({ ok: true });
      expect(s.route.returnFromSignIn).toHaveBeenCalledTimes(1);
      expect(s.state.signInOpenGeneration).toBe(4);
    },
  );

  it.each([
    [
      "the route ended sign-in mode already",
      (s: Scene) => s.route.returnFromSignIn.mockReturnValue(false),
    ],
    ["there is no route", (s: Scene) => (s.state.route = null)],
  ])("still retires the open generation when %s", async (_name, set) => {
    const s = scene();
    s.state.signInOpenGeneration = 4;
    set(s);
    expect(await s.run({ kind: "chatgpt.verification-return" })).toMatchObject({
      ok: true,
    });
    expect(s.state.signInOpenGeneration).toBeNull();
    expect(s.events).toContain("setChatGptSignInOpenGeneration:null");
  });
});

// ==== task group
function pendingAttachment(
  s: Scene,
  extra: Partial<PendingChatGptAttachmentTask> = {},
): PendingChatGptAttachmentTask {
  return {
    operationId,
    attachments: s.task.staged as never,
    expiresAt: preparedTask.expiresAt,
    conversationMark: 0,
    ...extra,
  };
}

function pendingReadonly(
  _s: Scene,
  extra: Partial<PendingChatGptReadonlyTask> = {},
): PendingChatGptReadonlyTask {
  return {
    operationId,
    workspaceId: fixtureWorkspaceId,
    workspaceLabel: "Demo project",
    relativePath: "docs/readme.md",
    bytes: 9,
    contextCharacters: 9,
    excludedPaths: [],
    expiresAt: preparedTask.expiresAt,
    conversationMark: 0,
    ...extra,
  };
}

// What Go says of the preview on screen; see modules/chat/domain/task.
function verdict(
  s: Scene,
  over: Partial<typeof stands> & { code?: string; refusal?: string },
) {
  s.task.go.current.mockResolvedValue(answered({ ...stands, ...over }));
}

// How a finished task becomes the Settings observation, by outcome.
function observationTable(protocol: string) {
  return [
    {
      name: "a completed task",
      task: { state: "completed", code: null },
      observation: () => ({
        state: "authenticated",
        profile: "chatgpt.app-partition/1",
        runtimeGeneration: `fixture-partition:${fixtureBuildId}`,
        buildId: fixtureBuildId,
        protocol,
      }),
    },
    {
      name: "a signed-out task",
      task: { state: "not_authenticated", code: "CHATGPT_SIGN_IN_REQUIRED" },
      observation: () => ({ state: "signed_out" }),
    },
    {
      name: "an unknown outcome",
      task: { state: "outcome_unknown", code: "CHATGPT_TASK_TIMEOUT" },
      observation: () => ({ state: "outcome_unknown" }),
    },
    {
      name: "an unreachable page",
      task: { state: "failed_before_submit", code: "CHATGPT_PAGE_UNREACHABLE" },
      observation: () => ({ state: "unreachable" }),
    },
    {
      name: "an app binding block",
      task: {
        state: "failed_before_submit",
        code: "CHATGPT_APP_SELECTION_MISSING",
      },
      observation: () => ({ state: "authenticated", binding: "blocked" }),
    },
    {
      name: "an unrecognised page",
      task: { state: "failed_before_submit", code: "CHATGPT_UI_UNRECOGNIZED" },
      observation: () => ({ state: "unsupported" }),
    },
  ];
}

describe("chatgpt.prepare-attachment-task", () => {
  const prepare = { kind: "chatgpt.prepare-attachment-task" };

  it("refuses a missing route before any other check", async () => {
    const s = scene();
    s.state.route = null;
    s.admission.reserveAdmitted("chatgpt-task");
    expect(failureOf(await s.run(prepare))).toBe("CHATGPT_ROUTE_UNAVAILABLE");
  });

  it("refuses an occupied chat lane before the conversation admission", async () => {
    const s = scene();
    s.admission.reserveAdmitted("chatgpt-task");
    s.state.conversationFailure = s.failure(
      "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
    );
    expect(failureOf(await s.run(prepare))).toBe("CHATGPT_TASK_IN_PROGRESS");
  });

  it("returns the conversation admission failure as is", async () => {
    const s = scene();
    s.state.conversationFailure = s.failure(
      "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
    );
    expect(failureOf(await s.run(prepare))).toBe(
      "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
    );
  });

  it.each([
    "CHATGPT_ATTACHMENT_STAGING_FAILED",
    "CHATGPT_ATTACHMENT_PREVIEW_PENDING",
    "CHATGPT_TASK_PREVIEW_PENDING",
    "SETTINGS_UNAVAILABLE",
    "CHATGPT_TASK_REQUIRES_REVIEW",
    "CHATGPT_CONNECTION_NOT_VERIFIED",
  ])("tells Go's refusal %s before picking", async (code) => {
    const s = scene();
    verdict(s, { refusal: code });
    expect(failureOf(await s.run(prepare))).toBe(code);
    expect(s.task.select).not.toHaveBeenCalled();
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("asks Go with the facts of the settings, naming the preview on screen", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    await s.run(prepare);
    expect(s.task.go.current).toHaveBeenCalledExactlyOnceWith({
      kind: "attachment",
      operationId,
      facts: taskFacts(s.state.snapshot as never, fixtureBuildId),
    });
  });

  it("refuses over a pending readonly preview", async () => {
    const s = scene();
    s.state.pendingReadonly = {} as never;
    expect(failureOf(await s.run(prepare))).toBe(
      "CHATGPT_ATTACHMENT_PREVIEW_PENDING",
    );
    expect(s.task.select).not.toHaveBeenCalled();
  });

  it("returns a current existing preview without picking or staging", async () => {
    const s = scene();
    const existing = pendingAttachment(s);
    s.state.pendingAttachment = existing;
    expect(await s.run(prepare)).toMatchObject({
      ok: true,
      evidence: { kind: "chatgpt.attachment-task-preview", operationId },
    });
    expect(s.task.select).not.toHaveBeenCalled();
    expect(s.task.go.prepare).not.toHaveBeenCalled();
    expect(s.state.pendingAttachment).toBe(existing);
  });

  it("discards a preview that no longer stands before staging a new one", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    verdict(s, { stands: false });
    expect(await s.run(prepare)).toMatchObject({ ok: true });
    expect(s.events.slice(0, 3)).toEqual([
      "setPendingChatGptAttachmentTask:null",
      `go.cancel:${operationId}:discard`,
      "select",
    ]);
  });

  it("fails when a stale preview's copies cannot be removed", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    verdict(s, { stands: false });
    s.task.go.cancel.mockResolvedValue(answered({ removed: false }));
    expect(failureOf(await s.run(prepare))).toBe(
      "CHATGPT_ATTACHMENT_STAGING_FAILED",
    );
    expect(s.task.select).not.toHaveBeenCalled();
  });

  // A discard the ledger may have stored is never shown as a refusal.
  it.each([
    ["lost", unanswered, "unknown"],
    ["refused", refused(), "refused"],
  ] as const)(
    "tells the window that a %s discard is %s",
    async (_name, answer, effect) => {
      const s = scene();
      s.state.pendingAttachment = pendingAttachment(s);
      s.task.go.cancel.mockResolvedValue(answer);
      const result = await s.run({
        kind: "chatgpt.cancel-attachment-task",
        operationId,
      });
      expect(
        configurationEffectOutcome(
          classifyConfigurationResponse({
            settled: "fulfilled",
            value: result,
          }),
        ),
      ).toBe(effect);
    },
  );

  it("fails when the ledger cannot discard a stale prepared task", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    verdict(s, { stands: false });
    s.task.go.cancel.mockResolvedValue(refused());
    expect(failureOf(await s.run(prepare))).toBe("CHATGPT_TASK_JOURNAL_FAILED");
    expect(s.task.select).not.toHaveBeenCalled();
  });

  it.each([
    ["cancelled", "CHATGPT_ATTACHMENT_PICKER_CANCELLED"],
    ["invalid", "CHATGPT_ATTACHMENT_SELECTION_INVALID"],
  ] as const)("maps a %s picker", async (selected, code) => {
    const s = scene();
    s.task.selected = selected;
    expect(failureOf(await s.run(prepare))).toBe(code);
    expect(s.task.go.prepare).not.toHaveBeenCalled();
  });

  it.each([
    ["a file too large", "CHATGPT_ATTACHMENT_TOO_LARGE"],
    ["a promotion in progress", "CHATGPT_TASK_PROMOTION_PENDING"],
    ["a ledger refusal", "CHATGPT_TASK_JOURNAL_FAILED"],
  ])("keeps nothing and asks nothing more after %s", async (_name, code) => {
    const s = scene();
    s.task.go.prepare.mockResolvedValue(refused(code));
    expect(failureOf(await s.run(prepare))).toBe(code);
    expect(s.task.go.cancel).not.toHaveBeenCalled();
    expect(s.state.pendingAttachment).toBeNull();
  });

  it("has Go drop the copies of a preparation that was not answered", async () => {
    const s = scene();
    s.task.go.prepare.mockResolvedValue(unanswered);
    expect(failureOf(await s.run(prepare))).toBe(
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    );
    expect(s.task.go.prepare).toHaveBeenCalledTimes(1);
    expect(s.task.go.cancel).toHaveBeenCalledExactlyOnceWith(
      expect.any(String),
      true,
    );
    expect(s.state.pendingAttachment).toBeNull();
  });

  it("fails without a Go core", async () => {
    const s = scene();
    s.state.go = null;
    expect(failureOf(await s.run(prepare))).toBe("CHATGPT_TASK_JOURNAL_FAILED");
    expect(s.task.select).not.toHaveBeenCalled();
  });

  it("stages nothing from a picker answered after Quit began", async () => {
    const s = scene();
    let answer!: () => void;
    s.task.selected = new Promise<readonly string[]>((resolve) => {
      answer = () => resolve(["/fixture/a.txt"]);
    }) as never;
    const preparing = s.run(prepare);
    await vi.waitFor(() => expect(s.task.select).toHaveBeenCalled());
    s.ports.operationLedger.stop();
    answer();
    expect(failureOf(await preparing)).toBe("CHATGPT_TASK_JOURNAL_FAILED");
    expect(s.task.go.prepare).not.toHaveBeenCalled();
    expect(s.state.pendingAttachment).toBeNull();
  });

  it("gives Go the picked paths once and shows the preview it answers", async () => {
    const s = scene();
    const result = await s.run(prepare);
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "chatgpt.attachment-task-preview",
        totalBytes: 12,
        expiresAt: preparedTask.expiresAt,
      },
    });
    expect(s.task.go.prepare).toHaveBeenCalledExactlyOnceWith({
      operationId: expect.any(String),
      kind: "attachment",
      facts: taskFacts(s.state.snapshot as never, fixtureBuildId),
      paths: [{ path: "/fixture/a.txt" }],
    });
    expect(s.state.pendingAttachment).toMatchObject({
      attachments: {
        operationId: s.task.go.prepare.mock.calls[0]![0].operationId,
        attachments: s.task.staged.attachments,
      },
      expiresAt: preparedTask.expiresAt,
    });
  });
});

describe("chatgpt.submit-attachment-task", () => {
  const submit = { kind: "chatgpt.submit-attachment-task", operationId };

  it("refuses a missing route before reserving the lane", async () => {
    const s = scene();
    s.state.route = null;
    expect(failureOf(await s.run(submit))).toBe("CHATGPT_ROUTE_UNAVAILABLE");
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it.each([
    [
      "occupied",
      (s: Scene) => void s.admission.reserveAdmitted("chatgpt-task"),
    ],
    ["closed", (s: Scene) => s.admission.beginQuit()],
  ])("refuses when the chat lane is %s", async (_name, set) => {
    const s = scene();
    set(s);
    s.state.pendingAttachment = pendingAttachment(s);
    expect(failureOf(await s.run(submit))).toBe("CHATGPT_TASK_IN_PROGRESS");
    expect(s.state.pendingAttachment).not.toBeNull();
  });

  it.each([
    ["no preview", null],
    ["another operation", "other"],
  ])("refuses %s and releases the lane", async (_name, which) => {
    const s = scene();
    if (which)
      s.state.pendingAttachment = pendingAttachment(s, {
        operationId: uuid(77),
      });
    expect(failureOf(await s.run(submit))).toBe(
      "CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND",
    );
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it.each([
    ["its copies were removed", true],
    ["a copy stayed", false],
  ])("drops an expired preview when %s", async (_name, removed) => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    s.task.go.submit.mockResolvedValue(
      answered({
        granted: false,
        code: "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED",
        dropped: { removed },
      }),
    );
    expect(failureOf(await s.run(submit))).toBe(
      "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED",
    );
    expect(s.state.pendingAttachment).toBeNull();
    // Go gave it up in the same command.
    expect(s.task.go.cancel).not.toHaveBeenCalled();
    expect(s.route.runReadonlyTask).not.toHaveBeenCalled();
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  // Through the real bridge: a contradicting verdict sends nothing.
  it.each([
    { granted: true },
    { ...permitted, code: "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED" },
    { ...permitted, dropped: { removed: true } },
    { granted: false },
  ])("gives the page nothing for the verdict %o", async (data) => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    const context = { profileId: "profile", backendGeneration: "1" };
    const bridge = new PreparedTaskBridge({
      verifiedContext: context,
      request: async (_method, _body, options = {}) => ({
        status: "ok",
        requestId: options.id!,
        operationId: options.operationId!,
        context,
        data: JSON.parse(JSON.stringify(data)),
      }),
    });
    s.task.go.submit.mockImplementation((command) => bridge.submit(command));
    expect(failureOf(await s.run(submit))).toBe(
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    );
    expect(s.events).not.toContain("route.runReadonlyTask");
    expect(s.state.pendingAttachment).toBeNull();
  });

  it.each([
    [
      { discard: "refused", code: "CHATGPT_TASK_JOURNAL_FAILED" },
      "CHATGPT_TASK_JOURNAL_FAILED",
    ],
    [
      { discard: "unknown", code: "CHATGPT_TASK_JOURNAL_FAILED" },
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    ],
  ] as const)(
    "tells the discard %o of an expired preview",
    async (discard, code) => {
      const s = scene();
      s.state.pendingAttachment = pendingAttachment(s);
      s.task.go.submit.mockResolvedValue(
        answered({
          granted: false,
          code: "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED",
          dropped: { removed: true, ...discard },
        }),
      );
      expect(failureOf(await s.run(submit))).toBe(code);
      expect(s.state.pendingAttachment).toBeNull();
    },
  );

  it.each(["SETTINGS_UNAVAILABLE", "CHATGPT_TASK_REQUIRES_REVIEW"])(
    "refuses with %s without discarding the preview",
    async (code) => {
      const s = scene();
      s.state.pendingAttachment = pendingAttachment(s);
      s.task.go.submit.mockResolvedValue(answered({ granted: false, code }));
      expect(failureOf(await s.run(submit))).toBe(code);
      expect(s.state.pendingAttachment).not.toBeNull();
      expect(s.task.go.cancel).not.toHaveBeenCalled();
      expect(s.route.runReadonlyTask).not.toHaveBeenCalled();
    },
  );

  it("tells Go whether the saved conversation is still the preview's", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    await s.run(submit);
    expect(s.task.go.current).not.toHaveBeenCalled();
    expect(s.task.go.submit).toHaveBeenCalledExactlyOnceWith({
      operationId,
      facts: taskFacts(s.state.snapshot as never, fixtureBuildId),
      saved: true,
    });
  });

  it("gives the page nothing beside a running conversation", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    s.state.conversationFailure = s.ports.configurationFailure(
      "CHATGPT_TASK_IN_PROGRESS",
    );
    expect(failureOf(await s.run(submit))).toBe("CHATGPT_TASK_IN_PROGRESS");
    expect(s.task.go.submit).not.toHaveBeenCalled();
    expect(s.state.pendingAttachment).not.toBeNull();
  });

  it("refuses without a Go core and keeps the preview", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    s.state.go = null;
    expect(failureOf(await s.run(submit))).toBe("CHATGPT_TASK_JOURNAL_FAILED");
    expect(s.state.pendingAttachment).not.toBeNull();
    expect(s.route.runReadonlyTask).not.toHaveBeenCalled();
  });

  it.each([
    [
      "a promotion in progress",
      refused("CHATGPT_TASK_PROMOTION_PENDING"),
      "CHATGPT_TASK_PROMOTION_PENDING",
    ],
    ["a ledger refusal", refused(), "CHATGPT_TASK_JOURNAL_FAILED"],
    [
      "a verdict that keeps it",
      answered({
        granted: false,
        code: "SETTINGS_UNAVAILABLE",
      }),
      "SETTINGS_UNAVAILABLE",
    ],
  ])(
    "keeps the preview and sends nothing after %s",
    async (_name, answer, code) => {
      const s = scene();
      s.state.pendingAttachment = pendingAttachment(s);
      s.task.go.submit.mockResolvedValue(answer);
      expect(failureOf(await s.run(submit))).toBe(code);
      expect(s.state.pendingAttachment).not.toBeNull();
      expect(s.route.runReadonlyTask).not.toHaveBeenCalled();
      expect(s.admission.occupied("chatgpt-task")).toBe(false);
    },
  );

  // The intent may be stored: no Send and no repeat.
  it("drops the preview and its copies when the permit is lost", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    s.task.go.submit.mockResolvedValue(unanswered);
    expect(failureOf(await s.run(submit))).toBe(
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    );
    expect(s.state.pendingAttachment).toBeNull();
    expect(s.task.go.cancel).toHaveBeenCalledExactlyOnceWith(operationId, true);
    expect(s.route.runReadonlyTask).not.toHaveBeenCalled();
    expect(failureOf(await s.run(submit))).toBe(
      "CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND",
    );
    expect(s.task.go.submit).toHaveBeenCalledTimes(1);
  });

  it("is waited for by Quit from its Send to its retained result", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    let release!: () => void;
    s.task.retention = new Promise((resolve) => (release = resolve));
    const sending = s.run(submit);
    await vi.waitFor(() =>
      expect(s.events).toContain("retain:completed:lane=held"),
    );

    const ledger = s.ports.operationLedger;
    ledger.stop();
    const closed = vi.fn();
    const sealing = ledger
      .seal(Date.now() + 5_000, Promise.resolve())
      .then(closed);
    // Nothing new is admitted after the claim.
    expect(failureOf(await s.run(submit))).toBe("CHATGPT_TASK_JOURNAL_FAILED");
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(closed).not.toHaveBeenCalled();
    expect(s.task.go.finish).not.toHaveBeenCalled();

    release();
    await sealing;
    expect(s.task.go.finish).toHaveBeenCalledTimes(1);
    expect((await sending).ok).toBe(true);
  });

  // A grant taken before the claim does not click after it.
  it("does not click a Send that Quit claimed after its grant", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    let clicked = false;
    s.route.runReadonlyTask.mockImplementationOnce((async (
      _prompt: string,
      _attachments: unknown,
      observer: { beforeSend(): boolean },
    ) => {
      s.ports.operationLedger.stop();
      const open = observer.beforeSend();
      clicked = open;
      return {
        state: open ? "completed" : "failed_before_submit",
        code: open ? null : "CHATGPT_SUBMIT_UNAVAILABLE",
        deltaCount: 0,
        observedCharacters: 0,
      };
    }) as never);
    await s.run(submit);
    expect(clicked).toBe(false);
    expect(s.task.go.finish).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ operationId, state: "failed_before_submit" }),
    );
  });

  it("sends once with the staged attachments and records the retained result", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    const result = await s.run(submit);
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "chatgpt.attachment-task",
        operationId,
        state: "completed",
        code: null,
        attachmentCount: 2,
        totalBytes: 12,
        deltaCount: 3,
        observedCharacters: 42,
        stagingCleanup: "removed",
        conversationContinuity: "retained",
        redelivered: false,
        deliveryAckRequired: true,
      },
    });
    expect(s.route.runReadonlyTask).toHaveBeenCalledExactlyOnceWith(
      "prompt text",
      s.task.staged.attachments,
      { beforeSend: expect.any(Function) },
    );
    expect(s.events).toEqual([
      `go.submit:${operationId}`,
      "setPendingChatGptAttachmentTask:null",
      "route.runReadonlyTask",
      "retain:completed:lane=held",
      `go.finish:${JSON.stringify({
        operationId,
        state: "completed",
        deltaCount: "3",
        observedCharacters: "42",
        page: { routed: true },
      })}`,
      "setRecoverableChatGptTask:value",
      `recordChatGptObservation:${JSON.stringify({
        state: "authenticated",
        profile: "chatgpt.app-partition/1",
        runtimeGeneration: `fixture-partition:${fixtureBuildId}`,
        buildId: fixtureBuildId,
        protocol: "chatgpt-page-attachment-task/1",
      })}`,
      "setRecoverableChatGptObservationPersisted:true",
    ]);
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("never retries a thrown send: the outcome is unknown", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    s.route.runReadonlyTask.mockRejectedValue(new Error("lost"));
    expect(await s.run(submit)).toMatchObject({
      ok: true,
      evidence: {
        state: "outcome_unknown",
        code: "CHATGPT_TASK_ERROR",
        deltaCount: 0,
        observedCharacters: 0,
      },
    });
    expect(s.route.runReadonlyTask).toHaveBeenCalledTimes(1);
    expect(s.configuration.recordChatGptObservation).toHaveBeenCalledWith({
      state: "outcome_unknown",
    });
  });

  it.each([
    [
      "a copy stayed",
      async (command: ChatTaskFinish) =>
        answered(finished(command, { removed: false })),
      "chatgpt.attachment-task",
      "retained",
    ],
    [
      "the command was not answered",
      async () => unanswered,
      "chatgpt.task-recovery",
      "unavailable",
    ],
  ])(
    "reports pending startup cleanup when %s",
    async (_name, answer, kind, conversationContinuity) => {
      const s = scene();
      s.state.pendingAttachment = pendingAttachment(s);
      s.task.go.finish.mockImplementation(answer);
      expect(await s.run(submit)).toMatchObject({
        ok: true,
        evidence: {
          kind,
          stagingCleanup: "pending_startup_cleanup",
          conversationContinuity,
        },
      });
      expect(s.task.go.finish).toHaveBeenCalledTimes(1);
      expect(s.route.runReadonlyTask).toHaveBeenCalledTimes(1);
      expect(s.admission.occupied("chatgpt-task")).toBe(false);
    },
  );

  it("records an unknown outcome and a persist-failed recovery when the result cannot be retained", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    s.task.go.finish.mockImplementation(async (command) =>
      answered(finished(command, { record: unanswered })),
    );
    expect(await s.run(submit)).toMatchObject({
      ok: true,
      evidence: {
        kind: "chatgpt.task-recovery",
        taskKind: "attachment",
        state: "outcome_unknown",
        code: "CHATGPT_TASK_RESULT_PERSIST_FAILED",
        attachmentCount: 2,
        totalBytes: 12,
        redelivered: false,
        deliveryAckRequired: false,
      },
    });
    expect(
      s.configuration.recordChatGptObservation,
    ).toHaveBeenCalledExactlyOnceWith({ state: "outcome_unknown" });
    expect(s.state.recoverable).toBeNull();
    expect(s.state.observationPersisted).toBe(false);
  });

  it("returns a failed outcome record instead of retaining it", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    s.task.go.finish.mockImplementation(async (command) =>
      answered(finished(command, { record: unanswered })),
    );
    s.configuration.recordChatGptObservation.mockResolvedValue({
      ok: false,
      error: "SETTINGS_WRITE_FAILED",
      snapshot: s.state.snapshot,
    } as never);
    expect(failureOf(await s.run(submit))).toBe("SETTINGS_WRITE_FAILED");
  });

  it("returns a failed observation record without marking it persisted", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    s.configuration.recordChatGptObservation.mockResolvedValue({
      ok: false,
      error: "SETTINGS_WRITE_FAILED",
      snapshot: s.state.snapshot,
    } as never);
    expect(failureOf(await s.run(submit))).toBe("SETTINGS_WRITE_FAILED");
    expect(s.state.observationPersisted).toBe(false);
  });

  it.each(observationTable("chatgpt-page-attachment-task/1"))(
    "records $name as the observation",
    async ({ task, observation }) => {
      const s = scene();
      s.state.pendingAttachment = pendingAttachment(s);
      s.route.runReadonlyTask.mockResolvedValue({
        deltaCount: 0,
        observedCharacters: 0,
        ...task,
      });
      expect(await s.run(submit)).toMatchObject({ ok: true });
      expect(s.configuration.recordChatGptObservation).toHaveBeenLastCalledWith(
        observation(),
      );
    },
  );
});

describe("chatgpt.cancel-attachment-task", () => {
  const cancel = { kind: "chatgpt.cancel-attachment-task", operationId };

  it("refuses an occupied chat lane before looking at the preview", async () => {
    const s = scene();
    s.admission.reserveAdmitted("chatgpt-task");
    expect(failureOf(await s.run(cancel))).toBe("CHATGPT_TASK_IN_PROGRESS");
  });

  it.each([
    ["no preview", null],
    ["another operation", "other"],
  ])("refuses %s", async (_name, which) => {
    const s = scene();
    if (which)
      s.state.pendingAttachment = pendingAttachment(s, {
        operationId: uuid(77),
      });
    expect(failureOf(await s.run(cancel))).toBe(
      "CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND",
    );
    expect(s.state.pendingAttachment === null).toBe(!which);
  });

  it("clears the preview, then has Go cancel the task", async () => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    expect(await s.run(cancel)).toMatchObject({ ok: true });
    expect(s.events).toEqual([
      "setPendingChatGptAttachmentTask:null",
      `go.cancel:${operationId}:discard`,
    ]);
  });

  it.each([
    [
      "a copy stayed",
      answered({ removed: false }),
      "CHATGPT_ATTACHMENT_STAGING_FAILED",
    ],
    ["Go refused", refused(), "CHATGPT_TASK_JOURNAL_FAILED"],
  ])("fails when %s", async (_name, answer, code) => {
    const s = scene();
    s.state.pendingAttachment = pendingAttachment(s);
    s.task.go.cancel.mockResolvedValue(answer);
    expect(failureOf(await s.run(cancel))).toBe(code);
    expect(s.state.pendingAttachment).toBeNull();
  });
});

describe("chatgpt.prepare-readonly-task", () => {
  const prepare = {
    kind: "chatgpt.prepare-readonly-task",
    workspaceId: fixtureWorkspaceId,
  };

  it("refuses an active readonly conversation first", async () => {
    const s = scene();
    activeConversation(s);
    s.state.route = null;
    expect(failureOf(await s.run(prepare))).toBe("CHATGPT_TASK_IN_PROGRESS");
  });

  it("refuses a missing route, then an occupied lane, then the conversation admission", async () => {
    const s = scene();
    s.state.route = null;
    expect(failureOf(await s.run(prepare))).toBe("CHATGPT_ROUTE_UNAVAILABLE");
    s.state.route = s.route;
    s.admission.reserveAdmitted("chatgpt-task");
    expect(failureOf(await s.run(prepare))).toBe("CHATGPT_TASK_IN_PROGRESS");
    const open = scene();
    open.state.conversationFailure = open.failure(
      "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
    );
    expect(failureOf(await open.run(prepare))).toBe(
      "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
    );
  });

  it("refuses a pending attachment preview without reserving the lane", async () => {
    const s = scene();
    s.state.pendingAttachment = {} as never;
    expect(failureOf(await s.run(prepare))).toBe(
      "CHATGPT_TASK_PREVIEW_PENDING",
    );
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it.each([
    "SETTINGS_UNAVAILABLE",
    "CHATGPT_TASK_REQUIRES_REVIEW",
    "CHATGPT_CONNECTION_NOT_VERIFIED",
    "WORKSPACE_NOT_FOUND",
    "WORKSPACE_VERIFICATION_REQUIRED",
  ])("tells Go's refusal %s and releases the lane", async (code) => {
    const s = scene();
    verdict(s, { refusal: code });
    expect(failureOf(await s.run(prepare))).toBe(code);
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
    expect(s.task.pick).not.toHaveBeenCalled();
  });

  // The question writes nothing: a lost answer is nothing unconfirmed.
  it.each([
    ["was not answered", unanswered, "CHATGPT_TASK_JOURNAL_FAILED"],
    ["was refused", refused(), "CHATGPT_TASK_JOURNAL_FAILED"],
  ])("picks nothing when the question %s", async (_name, answer, code) => {
    const s = scene();
    s.task.go.current.mockResolvedValue(answer);
    expect(failureOf(await s.run(prepare))).toBe(code);
    expect(s.task.pick).not.toHaveBeenCalled();
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("asks again when the settings changed under the question", async () => {
    const s = scene();
    s.task.go.current.mockImplementationOnce(async () => {
      s.state.snapshot = ready({ revision: 9, computer: { generation: 2 } });
      return answered({ ...stands, refusal: "SETTINGS_UNAVAILABLE" });
    });
    expect(await s.run(prepare)).toMatchObject({ ok: true });
    expect(s.task.go.current).toHaveBeenCalledTimes(2);
    expect(s.task.go.current.mock.calls[1]![0].facts).toEqual(
      taskFacts(s.state.snapshot as never, fixtureBuildId),
    );
  });

  it("refuses an unknown workspace", async () => {
    const s = scene();
    expect(failureOf(await s.run({ ...prepare, workspaceId: uuid(77) }))).toBe(
      "WORKSPACE_NOT_FOUND",
    );
  });

  it("returns a current preview for the same workspace without picking", async () => {
    const s = scene();
    s.state.pendingReadonly = pendingReadonly(s);
    expect(await s.run(prepare)).toMatchObject({
      ok: true,
      evidence: { kind: "chatgpt.readonly-task-preview", operationId },
    });
    expect(s.task.pick).not.toHaveBeenCalled();
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("refuses a current preview bound to another workspace", async () => {
    const s = scene();
    s.state.pendingReadonly = pendingReadonly(s, { workspaceId: uuid(77) });
    expect(failureOf(await s.run(prepare))).toBe(
      "CHATGPT_TASK_PREVIEW_PENDING",
    );
  });

  it("discards a preview that no longer stands before picking", async () => {
    const s = scene();
    s.state.pendingReadonly = pendingReadonly(s);
    verdict(s, { stands: false });
    expect(await s.run(prepare)).toMatchObject({ ok: true });
    expect(s.events.slice(0, 2)).toEqual([
      `discardReadonly:${operationId}`,
      "pick",
    ]);
  });

  it("requires review when a stale preview cannot be discarded", async () => {
    const s = scene();
    s.state.pendingReadonly = pendingReadonly(s);
    verdict(s, { stands: false });
    s.task.discardReadonly.mockResolvedValue(kept);
    expect(failureOf(await s.run(prepare))).toBe(
      "CHATGPT_TASK_REQUIRES_REVIEW",
    );
    expect(s.task.pick).not.toHaveBeenCalled();
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it.each([
    ["cancelled", "WORKSPACE_FILE_PICKER_CANCELLED"],
    ["invalid", "WORKSPACE_FILE_SELECTION_INVALID"],
  ] as const)("maps a %s file picker", async (picked, code) => {
    const s = scene();
    s.task.readonlyFile = picked;
    expect(failureOf(await s.run(prepare))).toBe(code);
    expect(s.core.prepareReadonlyTask).not.toHaveBeenCalled();
  });

  it("opens no picker while a connector serves", async () => {
    const s = scene();
    s.state.connectorServing = true;
    expect(failureOf(await s.run(prepare))).toBe("CONNECTOR_STOP_REQUIRED");
    expect(s.task.pick).not.toHaveBeenCalled();
    expect(s.core.prepareReadonlyTask).not.toHaveBeenCalled();
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("publishes nothing for a file picked while a connector began", async () => {
    const s = scene();
    s.task.pick.mockImplementation(() => {
      s.state.connectorServing = true;
    });
    expect(failureOf(await s.run(prepare))).toBe("CONNECTOR_STOP_REQUIRED");
    expect(s.task.pick).toHaveBeenCalledTimes(1);
    expect(s.core.prepareReadonlyTask).not.toHaveBeenCalled();
    expect(s.state.pendingReadonly).toBeNull();
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  // Go decides: it alone knows a start that began after the desktop's look.
  it.each(["CONNECTOR_STOP_REQUIRED", "AUTHORITY_CHANGE_IN_PROGRESS"])(
    "tells Go's refusal of the publication, %s",
    async (code) => {
      const s = scene();
      s.core.prepareReadonlyTask.mockResolvedValueOnce({
        status: "refused",
        code,
      });
      expect(failureOf(await s.run(prepare))).toBe(code);
      expect(s.state.pendingReadonly).toBeNull();
      expect(s.admission.occupied("chatgpt-task")).toBe(false);
    },
  );

  it("still shows a current preview while a connector serves", async () => {
    const s = scene();
    s.state.connectorServing = true;
    s.state.pendingReadonly = pendingReadonly(s);
    expect(await s.run(prepare)).toMatchObject({
      ok: true,
      evidence: { kind: "chatgpt.readonly-task-preview", operationId },
    });
  });

  it("refuses a missing Go core before reading", async () => {
    const s = scene();
    s.state.core = null;
    expect(failureOf(await s.run(prepare))).toBe("WORKSPACE_READ_FAILED");
  });

  it("has Go prepare the picked file once and publishes the preview it holds", async () => {
    const s = scene();
    const result = await s.run(prepare);
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "chatgpt.readonly-task-preview",
        relativePath: "docs/readme.md",
        bytes: 9,
      },
    });
    expect(s.core.prepareReadonlyTask).toHaveBeenCalledExactlyOnceWith({
      operationId: expect.any(String),
      workspaceId: fixtureWorkspaceId,
      workspaceLabel: "Demo project",
      relativePath: "docs/readme.md",
      facts: taskFacts(s.state.snapshot as never, fixtureBuildId),
    });
    expect(s.state.ledger!.begin).not.toHaveBeenCalled();
    expect(s.task.go.prepare).not.toHaveBeenCalled();
    expect(s.state.pendingReadonly).toEqual({
      operationId: s.core.prepareReadonlyTask.mock.calls[0]![0].operationId,
      workspaceId: fixtureWorkspaceId,
      workspaceLabel: "Demo project",
      relativePath: "docs/readme.md",
      bytes: 9,
      contextCharacters: 9,
      expiresAt: preparedTask.expiresAt,
      excludedPaths: expect.any(Array),
      conversationMark: 0,
    });
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it.each([
    ["WORKSPACE_PATH_REFUSED", "WORKSPACE_PATH_REFUSED"],
    ["WORKSPACE_VERIFICATION_REQUIRED", "WORKSPACE_VERIFICATION_REQUIRED"],
    ["AUTHORITY_EXPIRED", "WORKSPACE_READ_FAILED"],
    ["CHATGPT_PROMPT_TOO_LARGE", "CHATGPT_PROMPT_TOO_LARGE"],
    ["CHATGPT_TASK_PREVIEW_PENDING", "CHATGPT_TASK_PREVIEW_PENDING"],
    ["CHATGPT_TASK_IN_PROGRESS", "CHATGPT_TASK_IN_PROGRESS"],
    ["CHATGPT_ANOTHER", "CHATGPT_TASK_JOURNAL_FAILED"],
  ])("tells Go's refusal %s as %s and shows no preview", async (code, told) => {
    const s = scene();
    s.core.prepareReadonlyTask.mockResolvedValue(refused(code));
    expect(failureOf(await s.run(prepare))).toBe(told);
    expect(s.state.pendingReadonly).toBeNull();
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it.each(["unknown", "thrown"])(
    "requires review and asks nothing more after an answer that was %s",
    async (how) => {
      const s = scene();
      if (how === "thrown")
        s.core.prepareReadonlyTask.mockRejectedValue(new Error("lost"));
      else s.core.prepareReadonlyTask.mockResolvedValue(unanswered);
      expect(failureOf(await s.run(prepare))).toBe(
        "CHATGPT_TASK_REQUIRES_REVIEW",
      );
      expect(s.core.prepareReadonlyTask).toHaveBeenCalledTimes(1);
      expect(s.task.discardReadonly).not.toHaveBeenCalled();
      expect(s.state.pendingReadonly).toBeNull();
    },
  );

  it.each([
    [true, "CHATGPT_TASK_JOURNAL_FAILED"],
    [false, "CHATGPT_TASK_REQUIRES_REVIEW"],
  ])(
    "gives the preview up when Quit claimed meanwhile (discarded: %s)",
    async (discarded, code) => {
      const s = scene();
      s.core.prepareReadonlyTask.mockImplementation(async () => {
        s.ports.operationLedger.stop();
        return answered({
          expiresAt: preparedTask.expiresAt,
          bytes: "9",
          contextCharacters: 9,
        });
      });
      s.task.discardReadonly.mockResolvedValue(discarded ? done : kept);
      expect(failureOf(await s.run(prepare))).toBe(code);
      expect(s.task.discardReadonly).toHaveBeenCalledTimes(1);
      expect(s.state.pendingReadonly).toBeNull();
      expect(failureOf(await s.run(prepare))).toBe(
        "CHATGPT_TASK_JOURNAL_FAILED",
      );
      expect(s.core.prepareReadonlyTask).toHaveBeenCalledTimes(1);
    },
  );
});

describe("chatgpt readonly account commands", () => {
  const inspect = { kind: "chatgpt.inspect-readonly-account", operationId };
  const approve = {
    kind: "chatgpt.approve-readonly-account",
    operationId,
    confirmationId,
  };

  function prepared(s: Scene) {
    const pending = pendingReadonly(s);
    s.state.pendingReadonly = pending;
    return pending;
  }

  it.each([inspect, approve])(
    "$kind refuses an occupied chat lane first",
    async (value) => {
      const s = scene();
      prepared(s);
      s.admission.reserveAdmitted("chatgpt-task");
      expect(failureOf(await s.run(value))).toBe("CHATGPT_TASK_IN_PROGRESS");
    },
  );

  it.each([inspect, approve])(
    "$kind refuses a missing or other preview",
    async (value) => {
      const s = scene();
      expect(failureOf(await s.run(value))).toBe(
        "CHATGPT_TASK_PREVIEW_NOT_FOUND",
      );
      s.state.pendingReadonly = pendingReadonly(s, { operationId: uuid(77) });
      expect(failureOf(await s.run(value))).toBe(
        "CHATGPT_TASK_PREVIEW_NOT_FOUND",
      );
    },
  );

  it.each([
    ["no route", (s: Scene) => (s.state.route = null)],
    ["no core", (s: Scene) => (s.state.core = null)],
    [
      "a preview that is no longer current",
      (s: Scene) => s.task.current.mockResolvedValue(false),
    ],
  ])("refuses %s", async (_name, set) => {
    const s = scene();
    prepared(s);
    set(s);
    expect(failureOf(await s.run(inspect))).toBe(
      "CHATGPT_ACCOUNT_CONFIRMATION_INVALID",
    );
    expect(s.task.confirmations).toHaveLength(0);
  });

  it("refuses an approval without a prior inspection", async () => {
    const s = scene();
    prepared(s);
    expect(failureOf(await s.run(approve))).toBe(
      "CHATGPT_ACCOUNT_CONFIRMATION_INVALID",
    );
    expect(s.task.confirmations).toHaveLength(0);
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("creates one confirmation for the preview and reuses it", async () => {
    const s = scene();
    const pending = prepared(s);
    expect(await s.run(inspect)).toMatchObject({
      ok: true,
      evidence: { kind: "chatgpt.readonly-task-preview", operationId },
    });
    expect(s.task.confirmations).toHaveLength(1);
    expect(s.task.accountConfirmations.get(pending)).toBe(
      s.task.confirmations[0],
    );
    await s.run(inspect);
    expect(s.task.confirmations).toHaveLength(1);
    expect(s.task.confirmations[0]!.inspect).toHaveBeenCalledTimes(2);
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("holds the chat lane while inspecting and wires the confirmation to the route and core", async () => {
    const s = scene();
    prepared(s);
    let held = false;
    s.task.inspectAccount = async () => {
      held = s.admission.occupied("chatgpt-task");
    };
    await s.run(inspect);
    expect(held).toBe(true);
    const input = s.task.confirmations[0]!.input;
    expect(await input.current()).toBe(true);
    await input.read();
    expect(s.route.observeAccount).toHaveBeenCalledTimes(1);
    await input.approve({ approve: true });
    expect(s.core.readonlyTask.approve).toHaveBeenCalledWith({
      operationId,
      approve: true,
    });
  });

  it("approves the observed confirmation", async () => {
    const s = scene();
    prepared(s);
    await s.run(inspect);
    expect(await s.run(approve)).toMatchObject({ ok: true });
    expect(s.task.confirmations[0]!.confirm).toHaveBeenCalledExactlyOnceWith(
      confirmationId,
    );
  });

  it.each([
    ["inspect", inspect, "CHATGPT_ACCOUNT_CONFIRMATION_INVALID"],
    ["approve", approve, "CHATGPT_ACCOUNT_APPROVAL_UNCONFIRMED"],
  ])("reports a preview that lapsed during %s", async (_name, value, code) => {
    const s = scene();
    prepared(s);
    await s.run(inspect);
    s.task.current.mockResolvedValueOnce(true);
    s.task.inspectAccount = async () => {
      s.task.current.mockResolvedValue(false);
    };
    s.task.confirmAccount = async () => {
      s.task.current.mockResolvedValue(false);
    };
    expect(failureOf(await s.run(value))).toBe(code);
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it.each([
    [
      "inspect",
      inspect,
      new BridgeError("refused", "CHATGPT_ACCOUNT_CHANGED"),
      "CHATGPT_ACCOUNT_CHANGED",
    ],
    ["inspect", inspect, new Error("lost"), "CHATGPT_ACCOUNT_UNAVAILABLE"],
    [
      "approve",
      approve,
      new BridgeError("unavailable", "x"),
      "CHATGPT_ACCOUNT_UNAVAILABLE",
    ],
    [
      "approve",
      approve,
      new Error("lost"),
      "CHATGPT_ACCOUNT_APPROVAL_UNCONFIRMED",
    ],
  ])(
    "classifies a failed %s and releases the lane",
    async (_name, value, error, code) => {
      const s = scene();
      prepared(s);
      await s.run(inspect);
      s.task.inspectAccount = async () => {
        throw error;
      };
      s.task.confirmAccount = async () => {
        throw error;
      };
      expect(failureOf(await s.run(value))).toBe(code);
      expect(s.admission.occupied("chatgpt-task")).toBe(false);
    },
  );
});

describe("chatgpt.submit-readonly-task", () => {
  const submit = { kind: "chatgpt.submit-readonly-task", operationId };

  function approved(s: Scene, extra: Partial<PendingChatGptReadonlyTask> = {}) {
    const pending = pendingReadonly(s, extra);
    s.state.pendingReadonly = pending;
    s.task.accountConfirmations.set(pending, {
      projection: () => ({ state: "approved" }),
    });
    return pending;
  }

  it("refuses a missing route before reserving the lane", async () => {
    const s = scene();
    s.state.route = null;
    expect(failureOf(await s.run(submit))).toBe("CHATGPT_ROUTE_UNAVAILABLE");
  });

  it.each([
    [
      "occupied",
      (s: Scene) => void s.admission.reserveAdmitted("chatgpt-task"),
    ],
    ["closed", (s: Scene) => s.admission.beginQuit()],
  ])("refuses when the chat lane is %s", async (_name, set) => {
    const s = scene();
    s.state.pendingReadonly = pendingReadonly(s);
    set(s);
    expect(failureOf(await s.run(submit))).toBe("CHATGPT_TASK_IN_PROGRESS");
  });

  it.each([
    ["no preview", null],
    ["another operation", "other"],
  ])("refuses %s and releases the lane", async (_name, which) => {
    const s = scene();
    if (which)
      s.state.pendingReadonly = pendingReadonly(s, { operationId: uuid(77) });
    expect(failureOf(await s.run(submit))).toBe(
      "CHATGPT_TASK_PREVIEW_NOT_FOUND",
    );
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  // What Go answers of a preview it started no turn for.
  const over = (code: string, dropped: boolean) =>
    answered({ code, dropped, sent: false });

  it.each([
    "CHATGPT_TASK_PREVIEW_EXPIRED",
    "CHATGPT_TASK_REQUIRES_REVIEW",
    "CHATGPT_CONNECTION_NOT_VERIFIED",
    "WORKSPACE_VERIFICATION_REQUIRED",
  ])("clears the preview that Go dropped for %s", async (code) => {
    const s = scene();
    approved(s);
    s.core.readonlyTask.submit.mockResolvedValue(over(code, true));
    expect(failureOf(await s.run(submit))).toBe(code);
    expect(s.state.pendingReadonly).toBeNull();
    expect(s.state.goReadonlyConversation).toBeNull();
    expect(s.task.discardReadonly).not.toHaveBeenCalled();
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it.each([
    ["SETTINGS_UNAVAILABLE", "SETTINGS_UNAVAILABLE"],
    ["CHATGPT_CONVERSATION_BUSY", "CHATGPT_CONVERSATION_BUSY"],
    ["CHATGPT_CONVERSATION_REFUSED", "CHATGPT_CONVERSATION_REFUSED"],
    ["CHATGPT_TASK_PREVIEW_NOT_FOUND", "CHATGPT_TASK_PREVIEW_NOT_FOUND"],
    ["another", "CHATGPT_TASK_JOURNAL_FAILED"],
  ])("keeps the preview that Go did not send for %s", async (code, told) => {
    const s = scene();
    const pending = approved(s);
    s.core.readonlyTask.submit.mockResolvedValue(over(code, false));
    expect(failureOf(await s.run(submit))).toBe(told);
    expect(s.state.pendingReadonly).toBe(pending);
    expect(s.state.goReadonlyConversation).toBeNull();
  });

  // Nothing was queued, so nothing is pinned: the same preview is asked for
  // again, with a client of its own.
  it("sends a preview again after Go refused its turn", async () => {
    const s = scene();
    approved(s);
    s.core.readonlyTask.submit.mockResolvedValueOnce(
      over("CHATGPT_CONVERSATION_REFUSED", false),
    );
    expect(failureOf(await s.run(submit))).toBe("CHATGPT_CONVERSATION_REFUSED");
    expect(failureOf(await s.run(submit))).toBeNull();
    expect(s.core.readonlyTask.submit).toHaveBeenCalledTimes(2);
    expect(s.clients).toHaveLength(2);
    expect(s.state.goReadonlyConversation).not.toBeNull();
  });

  it.each([
    "CHATGPT_CONVERSATION_UNCONFIRMED",
    // The code of an answer that was lost.
    "CHATGPT_CONVERSATION_REFUSED",
  ])(
    "keeps the attempt pinned after an unknown answer with %s",
    async (code) => {
      const s = scene();
      const pending = approved(s);
      s.core.readonlyTask.submit.mockResolvedValue({ status: "unknown", code });
      expect(failureOf(await s.run(submit))).toBe(
        "CHATGPT_CONVERSATION_UNCONFIRMED",
      );
      expect(s.state.goReadonlyConversation).toMatchObject({ pending });
    },
  );

  it.each([
    [
      "an intent that stayed",
      { status: "unknown", code: "CHATGPT_TASK_REQUIRES_REVIEW" } as const,
      "CHATGPT_TASK_REQUIRES_REVIEW",
    ],
    [
      "a verdict that asks for a review",
      over("CHATGPT_TASK_REQUIRES_REVIEW", true),
      "CHATGPT_TASK_REQUIRES_REVIEW",
    ],
    [
      "a preview that is only over",
      over("CHATGPT_TASK_PREVIEW_EXPIRED", true),
      "CHATGPT_CONVERSATION_STATE_FAILED",
    ],
  ])(
    "tells %s beside a saved conversation that refuses",
    async (_name, answer, told) => {
      const s = scene();
      approved(s);
      s.state.record = {
        ...steadyRecord(),
        holds: () => false,
        refusal: () => "CHATGPT_CONVERSATION_STATE_FAILED",
      };
      s.core.readonlyTask.submit.mockResolvedValue(answer);
      expect(failureOf(await s.run(submit))).toBe(told);
    },
  );

  it("requires review when Go could not take the intent of a dropped preview back", async () => {
    const s = scene();
    const pending = approved(s);
    s.core.readonlyTask.submit.mockResolvedValue({
      status: "unknown",
      code: "CHATGPT_TASK_REQUIRES_REVIEW",
    });
    expect(failureOf(await s.run(submit))).toBe("CHATGPT_TASK_REQUIRES_REVIEW");
    expect(s.state.pendingReadonly).toBe(pending);
    expect(s.state.goReadonlyConversation).toBeNull();
  });

  it("asks nothing of Go with unavailable settings or after Quit claimed", async () => {
    const s = scene();
    approved(s);
    s.state.snapshot = unavailable;
    expect(failureOf(await s.run(submit))).toBe("SETTINGS_UNAVAILABLE");
    s.ports.operationLedger.stop();
    expect(failureOf(await s.run(submit))).toBe("CHATGPT_TASK_JOURNAL_FAILED");
    expect(s.core.readonlyTask.submit).not.toHaveBeenCalled();
    expect(s.state.goReadonlyConversation).toBeNull();
  });

  describe("on a Go admission", () => {
    it.each([
      ["the core is missing", (s: Scene) => (s.state.core = null)],
      ["the profile is missing", (s: Scene) => (s.state.profile = null)],
    ])("refuses when %s", async (_name, set) => {
      const s = scene();
      approved(s);
      set(s);
      expect(failureOf(await s.run(submit))).toBe("CHATGPT_ROUTE_UNAVAILABLE");
    });

    it("tells Go that the owner was never shown an approval", async () => {
      const s = scene();
      const pending = approved(s);
      s.core.readonlyTask.submit.mockResolvedValue(
        over("CHATGPT_ACCOUNT_CONFIRMATION_INVALID", false),
      );
      for (const state of ["observed", null]) {
        if (state)
          s.task.accountConfirmations.set(pending, {
            projection: () => ({ state }),
          });
        else s.task.accountConfirmations.delete(pending);
        expect(failureOf(await s.run(submit))).toBe(
          "CHATGPT_ACCOUNT_CONFIRMATION_INVALID",
        );
        expect(s.core.readonlyTask.submit).toHaveBeenLastCalledWith(
          expect.objectContaining({ confirmed: false }),
        );
        expect(s.state.goReadonlyConversation).toBeNull();
      }
    });

    it.each([
      [
        "throws",
        (s: Scene) =>
          s.state.capture.mockImplementation(() => {
            throw new Error("x");
          }),
      ],
      ["finds no profile", (s: Scene) => s.state.capture.mockReturnValue(null)],
      [
        "finds another digest",
        (s: Scene) =>
          s.state.capture.mockReturnValue({
            snapshot: { configSHA256: "d".repeat(64) },
          }),
      ],
    ])("refuses when the profile capture %s", async (_name, set) => {
      const s = scene();
      approved(s);
      set(s);
      expect(failureOf(await s.run(submit))).toBe("CHATGPT_ROUTE_UNAVAILABLE");
      expect(s.state.goReadonlyConversation).toBeNull();
    });

    it("pins the original attempt before its start and starts through the Go owner", async () => {
      const s = scene();
      const pending = approved(s);
      let pinned: unknown;
      let held: boolean | undefined;
      s.clientScript.start.mockImplementationOnce(async (send) => {
        await send();
        pinned = s.state.goReadonlyConversation;
        held = s.admission.occupied("chatgpt-task");
        return projection("5");
      });
      const running = s.run(submit);
      // The lane is held from before Go is asked: a repeated command waits.
      expect(failureOf(await s.run(submit))).toBe("CHATGPT_TASK_IN_PROGRESS");
      const result = await running;
      expect(pinned).toMatchObject({ pending, operationId, core: s.core });
      expect(held).toBe(true);
      expect(result).toMatchObject({
        ok: true,
        evidence: {
          kind: "chatgpt.readonly-conversation",
          operationId,
          cursor: "5",
        },
      });
      expect(s.core.readonlyTask.submit).toHaveBeenCalledExactlyOnceWith({
        operationId,
        facts: taskFacts(s.state.snapshot as never, fixtureBuildId),
        saved: true,
        confirmed: true,
        policy: { policy: true },
        profiles: [{ profile: true }],
        requested: {},
      });
      expect(s.clients[0]!.args).toEqual([s.core.chat]);
      expect(s.admission.occupied("chatgpt-task")).toBe(false);
      // A read-only task has its own one-shot: no permit of the ledger.
      expect(s.task.go.submit).not.toHaveBeenCalled();
      expect(s.route.runReadonlyTask).not.toHaveBeenCalled();
      expect(s.state.pendingReadonly).toBe(pending);
    });

    it("sends nothing for a turn that is not the task's", async () => {
      const s = scene();
      approved(s);
      s.core.readonlyTask.submit.mockResolvedValue(
        answered({
          started: {
            handle: { binding: { taskId: "other" } },
          } as unknown as ChatStarted,
          dropped: false,
          sent: true,
        }),
      );
      expect(failureOf(await s.run(submit))).toBe(
        "CHATGPT_CONVERSATION_UNCONFIRMED",
      );
      expect(s.state.goReadonlyConversation).not.toBeNull();
    });

    it.each([
      [
        "a refused start",
        new BridgeError("refused", "x"),
        "CHATGPT_CONVERSATION_REFUSED",
      ],
      [
        "an unknown start",
        new BridgeError("unknown", "x"),
        "CHATGPT_CONVERSATION_UNCONFIRMED",
      ],
      ["a plain failure", new Error("x"), "CHATGPT_CONVERSATION_UNCONFIRMED"],
    ])(
      "classifies %s and keeps the attempt pinned",
      async (_name, error, code) => {
        const s = scene();
        approved(s);
        s.clientScript.start.mockRejectedValue(error);
        expect(failureOf(await s.run(submit))).toBe(code);
        expect(s.state.goReadonlyConversation).not.toBeNull();
        expect(s.admission.occupied("chatgpt-task")).toBe(false);
      },
    );
  });
});

describe("chatgpt.cancel-readonly-task", () => {
  const cancel = { kind: "chatgpt.cancel-readonly-task", operationId };

  it("refuses its own started Send while that is still under way", async () => {
    const s = scene();
    const pending = pendingReadonly(s);
    s.state.pendingReadonly = pending;
    activeConversation(s, { pending });
    s.admission.reserveAdmitted("chatgpt-task");
    expect(failureOf(await s.run(cancel))).toBe("CHATGPT_CONVERSATION_REFUSED");
    expect(s.task.discardReadonly).not.toHaveBeenCalled();
  });

  it("keeps the preview and the conversation Go says was given to its Send", async () => {
    const s = scene();
    const pending = pendingReadonly(s);
    s.state.pendingReadonly = pending;
    const active = activeConversation(s, { pending });
    s.task.discardReadonly.mockResolvedValue({
      status: "kept",
      code: "CHATGPT_CONVERSATION_REFUSED",
    });
    expect(failureOf(await s.run(cancel))).toBe("CHATGPT_CONVERSATION_REFUSED");
    expect(s.state.goReadonlyConversation).toBe(active);
  });

  it("finds no preview beside a conversation for another operation", async () => {
    const s = scene();
    activeConversation(s, {
      pending: pendingReadonly(s, { operationId: uuid(77) }),
    });
    expect(failureOf(await s.run(cancel))).toBe(
      "CHATGPT_TASK_PREVIEW_NOT_FOUND",
    );
  });

  it("refuses an occupied chat lane", async () => {
    const s = scene();
    s.state.pendingReadonly = pendingReadonly(s);
    s.admission.reserveAdmitted("chatgpt-task");
    expect(failureOf(await s.run(cancel))).toBe("CHATGPT_TASK_IN_PROGRESS");
    expect(s.task.discardReadonly).not.toHaveBeenCalled();
  });

  it.each([
    ["no preview", null],
    ["another operation", "other"],
  ])("refuses %s", async (_name, which) => {
    const s = scene();
    if (which)
      s.state.pendingReadonly = pendingReadonly(s, { operationId: uuid(77) });
    expect(failureOf(await s.run(cancel))).toBe(
      "CHATGPT_TASK_PREVIEW_NOT_FOUND",
    );
    expect(s.task.discardReadonly).not.toHaveBeenCalled();
  });

  it("requires review and keeps the pinned conversation when the discard fails", async () => {
    const s = scene();
    const pending = pendingReadonly(s);
    s.state.pendingReadonly = pending;
    const active = activeConversation(s, { pending });
    s.task.discardReadonly.mockResolvedValue(kept);
    expect(failureOf(await s.run(cancel))).toBe("CHATGPT_TASK_REQUIRES_REVIEW");
    expect(s.state.goReadonlyConversation).toBe(active);
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("discards the preview under the lane and unpins its own conversation", async () => {
    const s = scene();
    const pending = pendingReadonly(s);
    s.state.pendingReadonly = pending;
    activeConversation(s, { pending });
    let held = false;
    s.task.discardReadonly.mockImplementation(async () => {
      held = s.admission.occupied("chatgpt-task");
      return done;
    });
    expect(await s.run(cancel)).toMatchObject({ ok: true });
    expect(held).toBe(true);
    expect(s.state.goReadonlyConversation).toBeNull();
    expect(s.admission.occupied("chatgpt-task")).toBe(false);
  });

  it.each([
    [
      "it belongs to another preview",
      (s: Scene, pending: PendingChatGptReadonlyTask) =>
        activeConversation(s, { pending: { ...pending } }),
    ],
    [
      "it was replaced while discarding",
      (s: Scene, pending: PendingChatGptReadonlyTask) => {
        const first = activeConversation(s, { pending });
        s.task.discardReadonly.mockImplementation(async () => {
          s.state.goReadonlyConversation = { ...first };
          return done;
        });
      },
    ],
  ])("keeps a conversation when %s", async (_name, set) => {
    const s = scene();
    const pending = pendingReadonly(s);
    s.state.pendingReadonly = pending;
    set(s, pending);
    expect(await s.run(cancel)).toMatchObject({ ok: true });
    expect(s.state.goReadonlyConversation).not.toBeNull();
    expect(s.events).not.toContain("setGoReadonlyConversation:null");
  });

  it("succeeds without a pinned conversation", async () => {
    const s = scene();
    s.state.pendingReadonly = pendingReadonly(s);
    expect(await s.run(cancel)).toMatchObject({ ok: true });
    expect(s.task.discardReadonly).toHaveBeenCalledTimes(1);
  });
});

describe("chatgpt command dispatch", () => {
  it("routes each command through exactly one case label and no inline body", async () => {
    const { readFile } = await import("node:fs/promises");
    const source = await readFile(
      new URL("./chatgpt.ts", import.meta.url),
      "utf8",
    );
    const labels = [...source.matchAll(/^\s+case "(chatgpt\.[\w-]+)":/gmu)].map(
      (match) => match[1],
    );
    expect(labels.filter((label, i) => labels.indexOf(label) !== i)).toEqual(
      [],
    );
    expect(source).not.toMatch(/case "chatgpt\.[\w-]+": \{/u);
  });
});

// Reset, preparation and submit take one lane; a preview lasts only as long as
// the record it was begun over.
describe("the saved conversation between a preview and its Send", () => {
  const reset = { kind: "chatgpt.reset-conversation" };
  const kept = { view: "retained", continuity: "retained" } as const;
  const lost = {
    status: "unknown",
    code: "CHATGPT_CONVERSATION_STATE_FAILED",
  } as const;
  const removed = {
    status: "done",
    value: { view: "new", continuity: "not_observed" },
  } as const;

  // The desktop's real owner of the record, over a scripted Go core.
  async function realRecord(s: Scene, remove: () => Promise<RetainedAnswer>) {
    const record = createRetainedConversation(() => ({
      recover: async () => ({ status: "done", value: kept }),
      retain: async () => ({ status: "done", value: kept }),
      remove,
    }));
    await record.recover(null);
    s.state.record = record;
    return record;
  }

  const flows = [
    {
      name: "attachment",
      prepare: { kind: "chatgpt.prepare-attachment-task" },
      submit: { kind: "chatgpt.submit-attachment-task", operationId },
      expired: "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED",
      notFound: "CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND",
      picker(s: Scene) {
        let answer!: () => void;
        s.task.selected = new Promise<readonly string[]>((resolve) => {
          answer = () => resolve(["/fixture/a.txt"]);
        }) as never;
        return () => answer();
      },
      asked: (s: Scene) => s.task.select,
      previewed: (s: Scene) => s.state.pendingAttachment,
      pend: (s: Scene) => {
        s.state.pendingAttachment = pendingAttachment(s);
      },
    },
    {
      name: "readonly",
      prepare: {
        kind: "chatgpt.prepare-readonly-task",
        workspaceId: fixtureWorkspaceId,
      },
      submit: { kind: "chatgpt.submit-readonly-task", operationId },
      expired: "CHATGPT_TASK_PREVIEW_EXPIRED",
      notFound: "CHATGPT_TASK_PREVIEW_NOT_FOUND",
      picker(s: Scene) {
        let answer!: () => void;
        s.task.readonlyFile = new Promise<string>((resolve) => {
          answer = () => resolve("docs/readme.md");
        }) as never;
        return () => answer();
      },
      asked: (s: Scene) => s.task.pick,
      previewed: (s: Scene) => s.state.pendingReadonly,
      pend: (s: Scene) => {
        const pending = pendingReadonly(s);
        s.state.pendingReadonly = pending;
        s.task.accountConfirmations.set(pending, {
          projection: () => ({ state: "approved" }),
        });
      },
    },
  ];
  const sent = (s: Scene) => [
    ...s.events.filter(
      (event) =>
        event.startsWith("go.submit") || event === "route.runReadonlyTask",
    ),
    ...s.clientScript.start.mock.calls,
  ];

  it.each(flows)(
    "publishes and sends no $name preview after a reset answered unknown under its picker",
    async (flow) => {
      const s = scene();
      await realRecord(s, async () => lost);
      const answer = flow.picker(s);
      const preparing = s.run(flow.prepare);
      await vi.waitFor(() => expect(flow.asked(s)).toHaveBeenCalled());
      expect(failureOf(await s.run(reset))).toBe(
        "CHATGPT_CONVERSATION_STATE_FAILED",
      );
      answer();
      expect(failureOf(await preparing)).toBe(
        "CHATGPT_CONVERSATION_STATE_FAILED",
      );
      expect(flow.previewed(s)).toBeNull();
      expect(s.task.go.prepare).not.toHaveBeenCalled();
      expect(failureOf(await s.run(flow.submit))).toBe(flow.notFound);
      expect(sent(s)).toEqual([]);
      expect(s.admission.occupied("chatgpt-task")).toBe(false);
    },
  );

  it.each(flows)(
    "publishes no $name preview picked for the record a reset removed",
    async (flow) => {
      const s = scene();
      await realRecord(s, async () => removed);
      const answer = flow.picker(s);
      const preparing = s.run(flow.prepare);
      await vi.waitFor(() => expect(flow.asked(s)).toHaveBeenCalled());
      expect(failureOf(await s.run(reset))).toBeNull();
      answer();
      expect(failureOf(await preparing)).toBe(flow.expired);
      expect(flow.previewed(s)).toBeNull();
    },
  );

  it.each(flows)(
    "sends no $name preview made over a record that changed since",
    async (flow) => {
      const s = scene();
      const record = await realRecord(s, async () => removed);
      // As Go: a preview made over another record is dropped, not sent.
      s.core.readonlyTask.submit.mockImplementation(async (body) =>
        (body as { saved: boolean }).saved
          ? answered({ started: startedTurn, dropped: false, sent: true })
          : answered({ code: flow.expired, dropped: true, sent: false }),
      );
      s.task.go.submit.mockImplementation(async (command) =>
        command.saved
          ? answered(permitted)
          : answered({
              granted: false,
              code: flow.expired,
              dropped: { removed: true },
            }),
      );
      flow.pend(s);
      s.state.pendingAttachment &&= {
        ...s.state.pendingAttachment,
        conversationMark: record.mark(),
      };
      s.state.pendingReadonly &&= {
        ...s.state.pendingReadonly,
        conversationMark: record.mark(),
      };
      await record.retain("completed", async () =>
        answered({ view: "retained", continuity: "retained" }),
      );
      expect(failureOf(await s.run(flow.submit))).toBe(flow.expired);
      expect(flow.previewed(s)).toBeNull();
      expect(s.route.runReadonlyTask).not.toHaveBeenCalled();
      expect(
        flow.name === "attachment"
          ? s.task.go.submit
          : s.core.readonlyTask.submit,
      ).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({ saved: false }),
      );
    },
  );

  it("refuses the attachment Send at the last look when the record changed after the permit", async () => {
    const s = scene();
    let mark = 0;
    s.state.record = {
      ...steadyRecord(),
      holds: (begun) => begun === mark,
    };
    flows[0]!.pend(s);
    let admitted: boolean | undefined;
    s.route.runReadonlyTask.mockImplementationOnce((async (
      _prompt: unknown,
      _files: unknown,
      observer: { beforeSend(): boolean },
    ) => {
      expect(observer.beforeSend()).toBe(true);
      mark += 1;
      admitted = observer.beforeSend();
      return {
        state: "failed_before_submit",
        code: "CHATGPT_SUBMIT_UNAVAILABLE",
        deltaCount: 0,
        observedCharacters: 0,
      };
    }) as never);
    await s.run(flows[0]!.submit);
    expect(admitted).toBe(false);
  });

  it.each(flows)(
    "admits no $name preparation or submit until a reset has reset the page",
    async (flow) => {
      const s = scene();
      let answer!: (value: RetainedAnswer) => void;
      await realRecord(s, () => new Promise((resolve) => (answer = resolve)));
      const resetting = s.run(reset);
      await vi.waitFor(() =>
        expect(s.admission.occupied("chatgpt-task")).toBe(true),
      );
      expect(failureOf(await s.run(flow.prepare))).toBe(
        "CHATGPT_TASK_IN_PROGRESS",
      );
      expect(failureOf(await s.run(flow.submit))).toBe(
        "CHATGPT_TASK_IN_PROGRESS",
      );
      expect(flow.asked(s)).not.toHaveBeenCalled();
      expect(s.route.resetConversation).not.toHaveBeenCalled();
      answer(removed);
      expect(failureOf(await resetting)).toBeNull();
      expect(s.route.resetConversation).toHaveBeenCalledTimes(1);
      expect(s.admission.occupied("chatgpt-task")).toBe(false);
    },
  );

  // The desktop's real rule of which conversation admits a task.
  function answersForTheConversation(s: Scene) {
    s.state.admissionFailure = createChatGptSession<ProductConfigurationResult>(
      {
        goReadonlyConversation: () => s.state.goReadonlyConversation,
        directChatStart: () => s.state.directChatStart,
        retainedConversation: s.state.record,
        configurationFailure: s.failure,
      } as never,
    ).admissionFailure;
  }

  async function converse(s: Scene) {
    const chat = { operationId: uuid(30) };
    expect(
      failureOf(await s.run({ kind: "chatgpt.inspect-chat-account", ...chat })),
    ).toBeNull();
    expect(
      failureOf(
        await s.run({
          kind: "chatgpt.start-conversation",
          ...chat,
          confirmationId,
          prompt: "hello",
        }),
      ),
    ).toBeNull();
    return s.state.goReadonlyConversation!;
  }

  it.each(flows)(
    "admits no second task over a conversation started under the $name picker",
    async (flow) => {
      const s = scene();
      answersForTheConversation(s);
      const answer = flow.picker(s);
      const preparing = s.run(flow.prepare);
      await vi.waitFor(() => expect(flow.asked(s)).toHaveBeenCalled());
      const pinned = await converse(s);
      const client = pinned.client;
      answer();
      expect(failureOf(await preparing)).toBe("CHATGPT_TASK_IN_PROGRESS");
      expect(flow.previewed(s)).toBeNull();
      expect(s.core.prepareReadonlyTask).not.toHaveBeenCalled();
      expect(s.task.go.prepare).not.toHaveBeenCalled();
      expect(failureOf(await s.run(flow.submit))).toBe(flow.notFound);
      expect(s.state.goReadonlyConversation).toBe(pinned);
      expect(pinned.client).toBe(client);
      expect(sent(s)).toEqual([]);
      expect(s.admission.occupied("chatgpt-task")).toBe(false);
    },
  );

  it.each(flows)(
    "sends no $name preview made before a conversation",
    async (flow) => {
      for (const running of [directStart, activeConversation]) {
        const s = scene();
        answersForTheConversation(s);
        flow.pend(s);
        const other = running(s);
        expect(failureOf(await s.run(flow.submit))).toBe(
          "CHATGPT_TASK_IN_PROGRESS",
        );
        expect(s.state.directChatStart ?? s.state.goReadonlyConversation).toBe(
          other,
        );
        expect(s.events.join()).not.toContain("setGoReadonlyConversation");
        expect(sent(s)).toEqual([]);
        // chat.readonly.submit withdraws off the pipe reader, which is safe
        // only where no page is observed (modules/chat/desktop/read).
        expect(s.core.readonlyTask.submit).not.toHaveBeenCalled();
        // The preview is the owner's to cancel or to send afterwards.
        expect(flow.previewed(s)).not.toBeNull();
        expect(s.admission.occupied("chatgpt-task")).toBe(false);
      }
    },
  );
});
