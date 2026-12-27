import { randomUUID } from "node:crypto";
import {
  chmodSync,
  mkdtempSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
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
import { profileParent } from "../support/settings";

vi.mock("electron", () => ({ app: {}, BrowserWindow: class {}, screen: {} }));

// A saved conversation an earlier release left, as it is or damaged, read at the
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

type Placed = Readonly<{
  record: string;
  /** The file's own mode, where others may read it. */
  mode?: number;
  /** The record directory is a link to the real one. */
  linked?: boolean;
}>;

/** The state directory as the earlier release left it. */
function left({ record, mode = 0o600, linked = false }: Placed) {
  const state = mkdtempSync(
    path.join(profileParent(), "farol-old-conversation-"),
  );
  directories.push(state);
  const folder = path.join(state, "chatgpt-conversation");
  const real = linked ? path.join(state, "elsewhere") : folder;
  mkdirSync(real, { mode: 0o700 });
  if (linked) symlinkSync(real, folder);
  const file = path.join(folder, "chatgpt-conversation.json");
  writeFileSync(file, record);
  chmodSync(file, mode);
  return { state, folder };
}

async function launch(state: string) {
  const core = await startSettingsCore(state);
  const bridge = new RetainedConversationBridge(core.client);
  // The window's notice that a file was kept aside.
  const notice = vi.fn();
  // Its notice that the conversation was not restored.
  const unread = vi.fn();
  const retained = createRetainedConversation(() => bridge, notice, unread);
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
  return { core, retained, notice, unread, address, session };
}

const own = "chatgpt-conversation.json";
const untold = "chatgpt-conversation.set-aside-1.untold.json";
const told = "chatgpt-conversation.set-aside-1.json";
const saved = JSON.parse(written) as object;
const newer = `${JSON.stringify({ ...saved, schema: 2 }, null, 2)}\n`;

// A record no run can use is set aside whole and said, and a new conversation
// may begin. One that is held for review, or that Go may not reach, stays where
// it is and refuses a task that would continue it.
const aside = { view: "new", refusal: null, file: untold, notices: 1 };
describe.each<
  Placed &
    Readonly<{
      name: string;
      view: string;
      refusal: string | null;
      file: string;
      notices: number;
    }>
>([
  {
    name: "unresolved",
    record: written,
    view: "review_required",
    refusal: "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
    file: own,
    notices: 0,
  },
  { name: "empty", record: "", ...aside },
  { name: "cut short", record: written.slice(0, 80), ...aside },
  { name: "newer", record: newer, ...aside },
  { name: "too large", record: written + " ".repeat(16 * 1024), ...aside },
  {
    name: "foreign",
    record: `${JSON.stringify(
      {
        ...saved,
        state: "retained",
        conversationUrl: "https://example.com/c/1",
        reason: null,
      },
      null,
      2,
    )}\n`,
    ...aside,
  },
  { name: "shared", record: written, mode: 0o644, ...aside },
  {
    name: "linked",
    record: "",
    linked: true,
    view: "unavailable",
    refusal: "CHATGPT_CONVERSATION_STATE_FAILED",
    file: own,
    notices: 0,
  },
])("a conversation of an earlier release: $name", (old) => {
  it("leaves the Full check to run and stays on disk", async () => {
    const { state, folder } = left(old);
    const started = await launch(state);
    try {
      expect(started.retained.view()).toBe(old.view);
      expect(started.address).toBeNull();
      expect(started.notice).toHaveBeenCalledTimes(old.notices);
      expect(started.unread).toHaveBeenCalledTimes(
        old.view === "unavailable" ? 1 : 0,
      );
      const refused = started.session.admissionFailure();
      if (old.refusal === null) expect(refused).toBeNull();
      else expect(refused).toMatchObject({ ok: false, error: old.refusal });
      const check = await fullCheck(started.session);
      expect(await check.run()).toMatchObject({
        ok: true,
        evidence: { state: "send_requested" },
      });
      expect(check.send).toHaveBeenCalledTimes(1);
      expect(readdirSync(folder)).toEqual([old.file]);
      expect(readFileSync(path.join(folder, old.file), "utf8")).toBe(
        old.record,
      );
    } finally {
      await stopSettingsCore(started.core);
    }
  });
});

describe("a conversation set aside", () => {
  it("is said at every start until the window had it, and keeps its bytes", async () => {
    const { state, folder } = left({ record: newer });
    // The second start has the notice read; the third has nothing to say.
    for (const [notices, reads, file] of [
      [1, false, untold],
      [1, true, told],
      [0, false, told],
    ] as const) {
      const started = await launch(state);
      try {
        expect(started.notice).toHaveBeenCalledTimes(notices);
        expect(started.retained.view()).toBe("new");
        if (reads) await started.retained.told();
        expect(readdirSync(folder)).toEqual([file]);
        expect(readFileSync(path.join(folder, file), "utf8")).toBe(newer);
      } finally {
        await stopSettingsCore(started.core);
      }
    }
  });
});
