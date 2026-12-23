import { mkdtemp, readdir, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  ProductConfigurationService,
  ProductSettingsStore,
  type ProductConfigurationDependencies,
  type SettingsLink,
} from "./product";
import type {
  CustodyCalls,
  CustodyReply,
  SettingsReply,
} from "../bridge/settings";
import type { SettingsDocumentState } from "../bridge/wire";
import { guidedSettingsFixture } from "../../../tests/fixtures/guided-onboarding";
import { taskPolicy } from "../../../tests/fixtures/task-policy";

// The desktop's view of the settings document over a scripted core: what it
// shows, what it asks Go and how it reads each answer. Go's own tests judge the
// changes themselves; tests/integration/settings-switch runs both together.
const roots: string[] = [];
afterEach(async () => {
  for (const root of roots.splice(0))
    await rm(root, { recursive: true, force: true });
});

const at = "2026-12-23T10:00:00.000Z";
const id = "00000000-0000-4000-8000-000000000001";
const done: SettingsReply = { status: "done" };

async function directory(): Promise<string> {
  const root = await realpath(
    await mkdtemp(path.join(tmpdir(), "farol-view-")),
  );
  roots.push(root);
  return root;
}

async function service(
  dependencies: ProductConfigurationDependencies = {},
  root?: string,
) {
  const state = root ?? (await directory());
  const view = new ProductConfigurationService(
    new ProductSettingsStore({ root: state }),
    {
      now: () => at,
      id: () => id,
      homeDirectory: "/fixture/home",
      ...dependencies,
    },
  );
  await view.initialize();
  return { view, root: state };
}

// A core that records each request and answers as told.
function core(answer: () => SettingsReply | Promise<SettingsReply>) {
  let show: (state: SettingsDocumentState) => void = () => {};
  let sequence = 0;
  const link = {
    change: vi.fn<SettingsLink["change"]>(async () => answer()),
    clear: vi.fn<SettingsLink["clear"]>(async () => answer()),
    release: vi.fn<SettingsLink["release"]>(async () => answer()),
    stopped: vi.fn<SettingsLink["stopped"]>(async () => answer()),
    custody: vi.fn(async (): Promise<CustodyReply> => answer()),
    follow: ((follower: typeof show) => {
      show = follower;
    }) as SettingsLink["follow"],
  };
  return {
    link,
    // Go shows the document as its own text.
    show: ({ document, error }: { document?: object; error?: string }) =>
      show({
        sequence: String(++sequence),
        served: "none",
        ...(document === undefined
          ? {}
          : {
              document: Buffer.from(JSON.stringify(document)).toString(
                "base64",
              ),
            }),
        ...(error === undefined ? {} : { error }),
      }),
    asked: () =>
      link.change.mock.calls.map(([kind, , input, revision]) => ({
        kind,
        input: JSON.parse(input) as unknown,
        ...(revision === undefined ? {} : { revision }),
      })),
  };
}

async function attached(
  answer: () => SettingsReply | Promise<SettingsReply> = () => done,
  dependencies: ProductConfigurationDependencies = {},
) {
  const { view, root } = await service(dependencies);
  const host = core(answer);
  view.attachDocuments(host.link);
  host.show({ document: guidedSettingsFixture() });
  return { view, root, ...host };
}

const shown = (view: ProductConfigurationService) => {
  const snapshot = view.snapshot();
  if (snapshot.status !== "ready") throw new Error("not ready");
  return snapshot.settings;
};

describe("before the core runs", () => {
  it("shows the saved document and writes nothing", async () => {
    const root = await directory();
    const saved = guidedSettingsFixture();
    await writeFile(path.join(root, "config.json"), JSON.stringify(saved), {
      mode: 0o600,
    });
    const { view } = await service({}, root);
    expect(shown(view)).toEqual(saved);
    await expect(readdir(root)).resolves.toEqual(["config.json"]);
  });

  it("shows a first run's defaults under the recorded computer, unsaved", async () => {
    const recorded = "00000000-0000-4000-8000-000000000009";
    const { view, root } = await service({ computerId: () => recorded });
    expect(shown(view).computer.computerId).toBe(recorded);
    await expect(readdir(root)).resolves.toEqual([]);
    // No state directory yet is a first run too.
    const absent = await service({}, path.join(root, "absent"));
    expect(shown(absent.view).computer.computerId).toBe(id);
  });

  it("shows why a file cannot be read", async () => {
    const root = await directory();
    await writeFile(path.join(root, "config.json"), "{", { mode: 0o600 });
    const { view } = await service({}, root);
    expect(view.snapshot()).toMatchObject({ status: "error" });
  });

  it("refuses every change and keeps what it showed", async () => {
    const { view } = await service();
    const before = view.snapshot();
    for (const result of [
      await view.updateGeneral({}),
      await view.clearPendingWorkspaceEdit(id),
    ])
      expect(result).toEqual({
        ok: false,
        error: "SETTINGS_UNAVAILABLE",
        snapshot: before,
      });
    await expect(
      view.commitOriginalStoppedSettings(id, selection, () => true),
    ).resolves.toEqual({ status: "not_written" });
    await view.releaseWorkspaceEditLease(id);
  });
});

describe("what Go answers", () => {
  it("is shown whole, and only what Go showed last", async () => {
    const h = await attached();
    const next = guidedSettingsFixture();
    next.revision += 1;
    h.show({ document: next });
    expect(shown(h.view)).toEqual(next);
    shown(h.view).revision = 0;
    expect(shown(h.view)).toEqual(next);
    h.show({ error: "SETTINGS_UNSAFE" });
    expect(h.view.snapshot()).toMatchObject({ status: "error" });
    h.show({ document: { schema: 99 } });
    expect(h.view.snapshot()).toMatchObject({ status: "error" });
  });

  it("is not replaced by reading the file once the core is attached", async () => {
    const h = await attached();
    const before = shown(h.view);
    await writeFile(path.join(h.root, "config.json"), "{", { mode: 0o600 });
    await h.view.initialize();
    expect(shown(h.view)).toEqual(before);
    expect(() => h.view.attachDocuments(h.link)).toThrow(
      "COMPUTER_AUTHORITY_ALREADY_BOUND",
    );
  });

  it.each<[SettingsReply, string]>([
    [{ status: "refused", code: "WORKSPACE_NOT_FOUND" }, "WORKSPACE_NOT_FOUND"],
    [{ status: "refused", code: "SOMETHING_NEWER" }, "SETTINGS_UNAVAILABLE"],
    [{ status: "unknown" }, "SETTINGS_WRITE_FAILED"],
    [
      { status: "unknown", code: "SETTINGS_INPUT_INVALID" },
      "SETTINGS_WRITE_FAILED",
    ],
    [
      { status: "unknown", code: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN" },
      "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    ],
  ])("reads %j as %s, asked once", async (reply, error) => {
    const h = await attached(() => reply);
    await expect(h.view.removeWorkspace("w")).resolves.toMatchObject({
      ok: false,
      error,
    });
    expect(h.link.change).toHaveBeenCalledOnce();
  });

  it.each<[CustodyReply, keyof CustodyCalls, string]>([
    [
      { status: "refused", code: "CONNECTOR_STOP_REQUIRED" },
      "configure",
      "CONNECTOR_STOP_REQUIRED",
    ],
    [
      { status: "refused", code: "computer_custody_newer" },
      "configure",
      "SETTINGS_UNAVAILABLE",
    ],
    [
      { status: "unknown" },
      "configure",
      "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
    ],
    [
      { status: "unknown", code: "CONNECTOR_STOP_REQUIRED" },
      "configure",
      "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
    ],
    [
      { status: "unknown" },
      "claim",
      "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    ],
    [
      { status: "unknown" },
      "clear",
      "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    ],
    [{ status: "unknown" }, "attach", "SETTINGS_WRITE_FAILED"],
  ])(
    "reads the key owner's %j to %s as %s, asked once",
    async (reply, call, error) => {
      const h = await attached();
      h.link.custody.mockResolvedValueOnce(reply);
      await expect(h.view.custody(call, {} as never)).resolves.toEqual({
        result: { ok: false, error, snapshot: h.view.snapshot() },
        answer: reply,
      });
      expect(h.link.custody).toHaveBeenCalledOnce();
    },
  );

  it("is asked one change at a time, in the callers' order", async () => {
    const waiting: ((reply: SettingsReply) => void)[] = [];
    const h = await attached(
      () => new Promise<SettingsReply>((resolve) => waiting.push(resolve)),
    );
    const first = h.view.renameComputer("a");
    const second = h.view.renameComputer("b");
    await vi.waitFor(() => expect(waiting).toHaveLength(1));
    expect(h.link.change).toHaveBeenCalledOnce();
    waiting[0]!(done);
    await first;
    await vi.waitFor(() => expect(waiting).toHaveLength(2));
    waiting[1]!(done);
    await second;
    expect(h.asked().map((call) => call.input)).toEqual([
      { name: "a" },
      { name: "b" },
    ]);
  });
});

const selection = {
  effectId: id,
  expectedRevision: 3,
  expectedDigest: "a".repeat(64),
  computerGeneration: 4,
  connectorGeneration: 5,
  consentDigest: "b".repeat(64),
};
const receipt = {
  effectId: id,
  revision: "4",
  documentDigest: "c".repeat(64),
  computerGeneration: "4",
  connectorGeneration: "5",
  consentDigest: "b".repeat(64),
};

describe("the requests", () => {
  const identity = { device: "1", inode: "2" };
  it.each<
    [string, (s: ProductConfigurationService) => Promise<unknown>, object]
  >([
    ["capture", (s) => s.captureLiveAttachment(), {}],
    ["general", (s) => s.updateGeneral({ a: 1 }), { a: 1 }],
    ["selectClient", (s) => s.recordSecureMcpTunnelClient({ a: 1 }), { a: 1 }],
    ["selectApp", (s) => s.selectSecureMcpChatGptApp({ a: 1 }), { a: 1 }],
    ["observeRuntime", (s) => s.recordSecureMcpRuntime({ a: 1 }), { a: 1 }],
    ["prepareChallenge", (s) => s.recordSecureMcpChallenge({ a: 1 }), { a: 1 }],
    ["publishStop", (s) => s.recordSecureMcpDrained(), { purpose: "update" }],
    [
      "add",
      (s) => s.addReadonlyWorkspace({ root: "/r" }),
      { root: "/r", id, home: "/fixture/home", access: "read" },
    ],
    ["remove", (s) => s.removeWorkspace("w"), { workspaceId: "w" }],
    [
      "exclude",
      (s) => s.updateWorkspaceExclusions("w", ["/x"]),
      { workspaceId: "w", excludedPaths: ["/x"] },
    ],
    [
      "access",
      (s) => s.updateWorkspaceAccess("w", "write"),
      { workspaceId: "w", access: "write" },
    ],
    [
      "history",
      (s) => s.updateWorkspaceGitHistory("w", true),
      { workspaceId: "w", approved: true },
    ],
    ["commands", (s) => s.updateComputerCommands("none"), { commands: "none" }],
    ["policy", (s) => s.updateComputerFilePolicy(""), { filePolicy: "" }],
    [
      "check",
      (s) => s.recordFolderAccessCheck("w", 2, "b", identity, true),
      {
        workspaceId: "w",
        expectedGeneration: 2,
        buildId: "b",
        rootIdentity: identity,
        success: true,
        at,
      },
    ],
    [
      "uncertain",
      (s) => s.recordComputerMutationOutcomeUnknown("w"),
      { workspaceId: "w" },
    ],
    [
      "observeChatGpt",
      (s) => s.recordChatGptObservation({ state: "signed_out" }),
      { observation: { state: "signed_out" }, preserve: false },
    ],
    ["codexHost", (s) => s.recordCodexHost({ a: 1 }), { a: 1 }],
    ["clearCodexRoute", (s) => s.clearCodexTaskRoute(), {}],
    ["codexLive", (s) => s.recordCodexHostLiveVerification({ a: 1 }), { a: 1 }],
    ["codexAgent", (s) => s.recordCodexAgentVerification({ a: 1 }), { a: 1 }],
    [
      "codexAgentFailure",
      (s) => s.recordCodexAgentFailure("f"),
      { failure: "f" },
    ],
    [
      "codexLiveFailure",
      (s) => s.recordCodexHostLiveFailure("f"),
      { failure: "f" },
    ],
    [
      "codexHostFailure",
      (s) => s.recordCodexHostFailure("f"),
      { failure: "f" },
    ],
    ["clearCodexHost", (s) => s.clearCodexHost(), {}],
    ["visitStep", (s) => s.markSetupVisited("verify"), { step: "verify" }],
  ])("asks Go for %s", async (kind, ask, input) => {
    const h = await attached();
    await ask(h.view);
    expect(h.asked()).toEqual([{ kind, input }]);
  });

  it("pins a route and a folder check to the revision they were made from", async () => {
    const h = await attached();
    await h.view.recordCodexTaskRoute({ a: 1 });
    await h.view.recordCodexTaskRoute({ a: 1 }, 7);
    await h.view.recordComputerVerification(
      "w",
      { profile: "p" },
      { rootIdentity: identity, expectedRevision: 9 },
    );
    expect(h.asked().map((call) => [call.kind, call.revision])).toEqual([
      ["codexRoute", shown(h.view).revision],
      ["codexRoute", 7],
      ["verify", 9],
    ]);
  });

  it("asks a first Finish only with current proof", async () => {
    const h = await attached();
    const journey = { currentStep: "connect", dismissed: true };
    const unfinished = guidedSettingsFixture();
    unfinished.setup.journey.dismissed = false;
    h.show({ document: unfinished });
    for (const predicate of [
      undefined,
      () => false,
      () => {
        throw new Error("lost");
      },
    ])
      await expect(
        h.view.setSetupJourney(journey, predicate),
      ).resolves.toMatchObject({ ok: false, error: "SETUP_INCOMPLETE" });
    expect(h.link.change).not.toHaveBeenCalled();
    await h.view.setSetupJourney(journey, () => true);
    await h.view.setSetupJourney({ currentStep: "computer", dismissed: false });
    expect(h.asked()).toEqual([
      {
        kind: "journey",
        input: { ...journey, complete: true },
        revision: unfinished.revision,
      },
      {
        kind: "journey",
        input: { currentStep: "computer", dismissed: false, complete: false },
      },
    ]);
  });

  it("asks a drift withdrawal only while the caller still admits it", async () => {
    const h = await attached();
    const drifted = [
      {
        workspaceId: "w",
        root: "/r",
        rootIdentity: identity,
        observed: '{"e":1}',
      },
    ];
    await expect(
      h.view.withdrawDriftedWorkspaceChecks(drifted, () => false),
    ).resolves.toMatchObject({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    await expect(
      h.view.withdrawDriftedWorkspaceChecks([]),
    ).resolves.toMatchObject({ ok: false });
    await expect(
      h.view.withdrawDriftedWorkspaceChecks([
        { ...drifted[0]!, observed: "{" },
      ]),
    ).resolves.toMatchObject({ ok: false, error: "WORKSPACE_ROOT_CHANGED" });
    expect(h.link.change).not.toHaveBeenCalled();
    await h.view.withdrawDriftedWorkspaceChecks(drifted);
    expect(h.asked()).toEqual([
      {
        kind: "drift",
        input: {
          drifted: [
            {
              workspaceId: "w",
              root: "/r",
              rootIdentity: identity,
              evidence: { e: 1 },
            },
          ],
        },
      },
    ]);
  });

  it.each<[SettingsReply, string]>([
    [{ status: "done", receipt }, "committed"],
    [{ status: "done" }, "unknown"],
    [{ status: "refused" }, "not_written"],
    [{ status: "unknown" }, "unknown"],
  ])("reads a stopped publication %j as %s", async (reply, status) => {
    const h = await attached(() => reply);
    await expect(
      h.view.commitOriginalStoppedSettings(id, selection, () => true),
    ).resolves.toMatchObject({ status });
    expect(h.link.stopped).toHaveBeenCalledExactlyOnceWith({
      parentOperationId: id,
      effectId: id,
      expectedRevision: "3",
      expectedDigest: "a".repeat(64),
      computerGeneration: "4",
      connectorGeneration: "5",
      consentDigest: "b".repeat(64),
      now: at,
    });
  });

  it("does not ask a stopped publication the caller no longer admits", async () => {
    const h = await attached();
    await expect(
      h.view.commitOriginalStoppedSettings(id, selection, () => false),
    ).resolves.toEqual({ status: "not_written" });
    expect(h.link.stopped).not.toHaveBeenCalled();
  });

  it("names the older record to clear and the hold to give up", async () => {
    const h = await attached();
    await h.view.clearPendingWorkspaceEdit("older");
    await h.view.releaseWorkspaceEditLease("held");
    expect(h.link.clear).toHaveBeenCalledExactlyOnceWith("older");
    expect(h.link.release).toHaveBeenCalledExactlyOnceWith("held");
  });
});

describe("the Task model", () => {
  it("is resolved over the shown revision and dropped when that one moved", async () => {
    let move: () => void = () => {};
    const taskModelPolicy = vi.fn(async () => {
      move();
      return { status: "policy-invalid" as const };
    });
    const h = await attached(() => done, {
      taskModelPolicy: taskModelPolicy as never,
    });
    const document = { ...guidedSettingsFixture(), tasks: taskPolicy() };
    h.show({ document });
    await expect(h.view.resolveTaskModel({})).resolves.toEqual({
      status: "policy-invalid",
    });
    expect(taskModelPolicy).toHaveBeenCalledExactlyOnceWith(
      document.revision,
      document.tasks,
      {},
    );
    move = () => h.show({ document });
    await expect(h.view.resolveTaskModel({})).resolves.toEqual({
      status: "unavailable",
    });
    const none = await attached();
    await expect(none.view.resolveTaskModel({})).resolves.toEqual({
      status: "unavailable",
    });
  });
});
