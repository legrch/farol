import { randomUUID } from "node:crypto";
import { vi } from "vitest";
import { createConfigurationDeep } from "../../apps/desktop/configuration/deep";
import { connectorCheckWorkspace } from "../../apps/desktop/connector/check";
import type { OperationRecord } from "../../apps/desktop/bridge/operation";
import { createOperationLedger } from "../../apps/desktop/chat/ledger";
import { memoryLedger } from "./ledger";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../fixtures/guided-onboarding";
import { scriptedDeepPorts } from "./deep-configuration-ports";
import { openAdmission, openAuthority } from "./desktop-admission";

// Test-only. The desktop's own ledger rules run over a ledger in memory; the
// route, connector, owner and every main-owned helper are scripted. This exercises the
// deep-test orchestration, not an Electron view, a provider, a native connector
// or an installation.
export type DeepRouteResult = {
  state: string;
  code: string | null;
  deltaCount: number;
  observedCharacters: number;
};
export type DeepObserver = {
  manualDeepTest: boolean;
  manualSubmissionOnly: boolean;
  beforeSend: () => boolean;
  onDispatchIntent: () => Promise<void>;
};

export const sendRequested: DeepRouteResult = {
  state: "send_requested",
  code: null,
  deltaCount: 0,
  observedCharacters: 0,
};

export function readySettings() {
  return guidedSettingsFixture();
}

export async function deepFixture() {
  const settings = readySettings();
  const state = {
    snapshot: { status: "ready", settings } as unknown,
    owner: null as unknown,
    core: null as unknown,
    connector: null as unknown,
    route: null as unknown,
    liveRoutes: new Map<string, unknown>(),
    selectedTaskId: "",
    section: "browser",
    shellOverlay: "none",
    browserHome: true,
    recoveryReady: true,
    recoverable: [] as readonly OperationRecord[],
    pendingReadonly: null as object | null,
    pendingAttachment: null as object | null,
    recoverableTask: null as object | null,
    connectorStart: null as Promise<void> | null,
    fenceAdmissible: true,
    runtimeUncertain: false,
    directStart: null as object | null,
    readonlyConversation: null as object | null,
    pageVisible: true,
    bindingCurrent: true,
    appName: "Farol" as string | null,
    attachment: {
      challengeSha256: "c".repeat(64),
      workspaceId: null,
    } as { challengeSha256: string; workspaceId: string | null } | null,
    workspaceSelection: null as string | null | undefined,
    targetValid: true,
    binding: { buildId: fixtureBuildId, connectorGeneration: "1" },
    tunnelObservation: null as unknown,
    running: true,
    unresolvedEffect: false,
    backendAvailable: true,
  };
  const events: string[] = [];
  const recordSecureMcpChallenge = vi.fn(async (): Promise<unknown> => {
    events.push("challenge");
    return { ok: false, error: "SETTINGS_UNAVAILABLE" };
  });
  const owner = {
    snapshot: () => state.snapshot,
    recordSecureMcpChallenge,
  };
  const core = {
    get backendAvailable() {
      return state.backendAvailable;
    },
    currentComputerConnectorBinding: () => state.binding,
  };
  const connector = {
    isRunning: () => state.running,
    hasUnresolvedEffect: () => state.unresolvedEffect,
    getTunnelObservation: () => state.tunnelObservation,
  };
  const send = vi.fn<(prompt: string) => void>();
  const route = {
    captureManualTaskTarget: vi.fn(() => () => state.targetValid),
    runReadonlyTask: vi.fn(
      async (
        _prompt: string,
        _attachments: readonly unknown[],
        observer: DeepObserver,
      ): Promise<DeepRouteResult> => {
        await observer.onDispatchIntent();
        if (!observer.beforeSend())
          return {
            state: "failed_before_submit",
            code: "CHATGPT_SUBMIT_UNAVAILABLE",
            deltaCount: 0,
            observedCharacters: 0,
          };
        send(_prompt);
        return sendRequested;
      },
    ),
  };
  state.owner = owner;
  state.core = core;
  state.connector = connector;
  state.route = route;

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
  const ledger = memoryLedger();
  const operationLedger = createOperationLedger(() => ledger.bridge);
  const bindingCurrent = vi.fn(
    (_settings: unknown, _expected: unknown) => state.bindingCurrent,
  );
  const ports = scriptedDeepPorts({
    configuration: () => state.owner as never,
    desktopGoCore: () => state.core as never,
    secureMcpConnectorRuntime: () => state.connector as never,
    chatGptRoute: () => state.route as never,
    liveTaskRoutes: state.liveRoutes as never,
    selectedTaskId: () => state.selectedTaskId,
    section: () => state.section,
    shellOverlay: () => state.shellOverlay,
    browserHomeSurfaceOpen: () => state.browserHome,
    setBrowserHomeSurfaceOpen: (value) => {
      state.browserHome = value;
    },
    deepTestRecoveryReady: () => state.recoveryReady,
    setDeepTestRecoveryReady: (value) => {
      state.recoveryReady = value;
    },
    recoverableDeepTests: () => state.recoverable,
    setRecoverableDeepTests: (value) => {
      state.recoverable = value;
    },
    pendingChatGptReadonlyTask: () => state.pendingReadonly,
    pendingChatGptAttachmentTask: () => state.pendingAttachment,
    recoverableChatGptTask: () => state.recoverableTask,
    connectorStartInFlight: () => state.connectorStart,
    summaryFenceRecovery: () => null,
    desktopAdmission: admission,
    authority: openAuthority(),
    operationLedger,
    buildIdentity: { buildId: fixtureBuildId },
    configurationFailure: ((error: string) => ({ ok: false, error })) as never,
    directChatStart: () => state.directStart,
    goReadonlyConversation: () => state.readonlyConversation,
    currentSurfaceLayout: () => ({ pageVisible: state.pageVisible }),
    connectorRuntimeUncertain: (() => state.runtimeUncertain) as never,
    computerConnectorAdmission: (() => ({
      admissible: state.fenceAdmissible,
    })) as never,
    currentConnectorAttachment: (() => state.attachment) as never,
    selectedConnectorApp: (() => state.appName) as never,
    connectorCheckWorkspace: (settings) =>
      state.workspaceSelection === undefined
        ? connectorCheckWorkspace(settings)
        : state.workspaceSelection,
    connectorAppBindingCurrent: bindingCurrent,
  });
  const deep = createConfigurationDeep(ports);

  const run = (
    id: string = randomUUID(),
    taskId = "",
    test?: "connection" | "deep",
  ) =>
    deep.runManualDeepTest(id, taskId, test) as Promise<unknown> as Promise<{
      ok: boolean;
      error?: string;
      evidence?: { kind: string; state?: string; code?: string | null };
    }>;
  return {
    state,
    settings,
    events,
    ledger,
    operationLedger,
    owner,
    route,
    send,
    admission,
    deep,
    run,
    recordSecureMcpChallenge,
    bindingCurrent,
  };
}

export type DeepFixture = Awaited<ReturnType<typeof deepFixture>>;
