import { randomUUID } from "node:crypto";
import {
  mkdtempSync,
  mkdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterAll, describe, expect, it, vi } from "vitest";

import { RetainedConversationBridge } from "../../apps/desktop/bridge/retained";
import { createRetainedConversation } from "../../apps/desktop/chat/retained";
import { createChatGptSession } from "../../apps/desktop/chat/session";
import {
  assembleConfiguration,
  type ConfigurationAssemblyPorts,
} from "../../apps/desktop/configuration/assembly";
import { connectorCells, recoveryCells } from "../../apps/desktop/host/state";
import type { ProductConfigurationResult } from "../../src/pkg/product-settings/contract";
import { fixtureBuildId } from "../fixtures/guided-onboarding";
import { deepFixture, readySettings } from "../support/deep-test-fixture";
import { openAuthority } from "../support/desktop-admission";
import { startSettingsCore, stopSettingsCore } from "../support/rules";

vi.mock("electron", () => ({ app: {}, BrowserWindow: class {}, screen: {} }));

// A conversation an earlier release left that no window can clear, read at the
// start by the real engine, and the Full check beside it, asked as the window
// asks it and composed as the app composes it. The page, the connector and the
// settings are scripted.
const directories: string[] = [];
afterAll(() => {
  for (const directory of directories)
    rmSync(directory, { recursive: true, force: true });
});

// The whole file as release 0.5.34 writes it: two spaces, a final newline, the
// folder and the file closed to others.
const written = `${JSON.stringify(
  {
    schema: 1,
    state: "unresolved",
    operationId: "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a11",
    conversationUrl: null,
    reason: "CHATGPT_CONVERSATION_URL_UNAVAILABLE",
    updatedAt: "2026-11-24T10:00:00.123Z",
  },
  null,
  2,
)}\n`;

const failure = (error: string) => ({
  ok: false,
  error,
  snapshot: { status: "error" },
});

/** The Full check of the assembled app, over what the launched session admits. */
async function fullCheck(
  session: Awaited<ReturnType<typeof launch>>["session"],
) {
  const check = await deepFixture();
  const { state } = check;
  const settings = readySettings();
  const { secureMcp } = settings.connectors;
  const chatgptApp = {
    name: "Farol",
    tunnelId: secureMcp.tunnelId,
    connectorGeneration: secureMcp.generation,
  };
  state.snapshot = {
    status: "ready",
    settings: {
      ...settings,
      connectors: {
        ...settings.connectors,
        secureMcp: { ...secureMcp, chatgptApp },
      },
    },
  };
  const connectorState = connectorCells();
  connectorState.runtime.set(state.connector as never);
  const recovery = recoveryCells();
  recovery.deepTestsReady.set(true);
  const app = assembleConfiguration({
    connector: {},
    connectorState,
    recovery,
    signIn: { check: {}, generation: {}, openGeneration: {}, outcome: {} },
    env: {},
    configuration: () => state.owner,
    desktopGoCore: () => state.core,
    desktopAuthority: openAuthority(),
    desktopAdmission: check.admission,
    operationsStore: () => ({
      record: () => undefined,
      setWorkspaceLabels: () => undefined,
    }),
    operationLedger: check.operationLedger,
    buildIdentity: { buildId: fixtureBuildId },
    configurationFailure: failure,
    chatGptConversationAdmissionFailure: session.admissionFailure,
    chatGptRoute: () => state.route,
    liveTaskRoutes: state.liveRoutes,
    selectedTaskId: () => state.selectedTaskId,
    section: () => state.section,
    shellOverlay: () => state.shellOverlay,
    browserHomeSurfaceOpen: () => state.browserHome,
    setBrowserHomeSurfaceOpen: () => undefined,
    currentSurfaceLayout: () => ({ pageVisible: true }),
    summaryFenceRecovery: () => ({ status: "reconciled", unresolved: 0 }),
    pendingChatGptReadonlyTask: () => null,
    pendingChatGptAttachmentTask: () => null,
    directChatStart: () => null,
    goReadonlyConversation: () => null,
    deepTestAcknowledgements: new Map(),
    deepTestRequests: new Map(),
    lostChat: { answer: () => null },
  } as unknown as ConfigurationAssemblyPorts);
  return {
    send: check.send,
    run: () =>
      app.configureProduct({
        kind: "chatgpt.run-deep-test",
        operationId: randomUUID(),
        taskId: "",
      }),
  };
}

async function launch(record: string) {
  const state = mkdtempSync(path.join(os.tmpdir(), "farol-old-conversation-"));
  directories.push(state);
  const folder = path.join(state, "chatgpt-conversation");
  const file = path.join(folder, "chatgpt-conversation.json");
  mkdirSync(folder, { mode: 0o700 });
  writeFileSync(file, record, { mode: 0o600 });
  const core = await startSettingsCore(state);
  const bridge = new RetainedConversationBridge(core.client);
  const retained = createRetainedConversation(() => bridge);
  // What the start does before it opens the page.
  const address = await retained.recover(null);
  const session = createChatGptSession({
    retainedConversation: retained,
    goReadonlyConversation: () => null,
    directChatStart: () => null,
    configurationFailure: failure,
  } as never) as ReturnType<
    typeof createChatGptSession<ProductConfigurationResult>
  >;
  return { core, file, retained, address, session };
}

describe.each([
  {
    name: "unresolved",
    record: written,
    view: "review_required",
    refusal: "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
  },
  {
    name: "unreadable",
    record: "",
    view: "unavailable",
    refusal: "CHATGPT_CONVERSATION_STATE_FAILED",
  },
])("a $name conversation of an earlier release", (old) => {
  it("leaves the Full check to run and stays on disk", async () => {
    const started = await launch(old.record);
    try {
      expect(started.retained.view()).toBe(old.view);
      expect(started.address).toBeNull();
      // A task that would continue the conversation is still refused.
      expect(started.session.admissionFailure()).toMatchObject({
        ok: false,
        error: old.refusal,
      });
      const check = await fullCheck(started.session);
      expect(await check.run()).toMatchObject({
        ok: true,
        evidence: { state: "send_requested" },
      });
      expect(check.send).toHaveBeenCalledTimes(1);
      expect(readFileSync(started.file, "utf8")).toBe(old.record);
    } finally {
      await stopSettingsCore(started.core);
    }
  });
});
