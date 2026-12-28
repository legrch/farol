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
} from "../bridge/computer/settings";
import type { SettingsDocumentState } from "../bridge/wire";
import { guidedSettingsFixture } from "../../../tests/fixtures/guided-onboarding";
import { firstSettings } from "../../../tests/support/first-run";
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
    { now: () => at, ...dependencies },
  );
  await view.initialize();
  return { view, root: state };
}

// A core that records each request and answers as told.
function core(answer: () => SettingsReply | Promise<SettingsReply>) {
  let show: (state: SettingsDocumentState) => void = () => {};
  let announce = () => {};
  let sequence = 0;
  const link = {
    change: vi.fn<SettingsLink["change"]>(async () => answer()),
    custody: vi.fn(async (): Promise<CustodyReply> => answer()),
    settled: vi.fn(async () => true),
    refresh: vi.fn(async () => {}),
    follow: ((follower: typeof show, told = () => {}) => {
      show = follower;
      announce = told;
    }) as SettingsLink["follow"],
  };
  return {
    link,
    announce: () => announce(),
    // Go shows the document as its own text.
    show: ({
      document,
      error,
      ...said
    }: { document?: object; error?: string } & Pick<
      SettingsDocumentState,
      "held" | "withheld"
    >) =>
      show({
        ...said,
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
      link.change.mock.calls.map(([kind, , input]) => ({
        kind,
        input: JSON.parse(input) as unknown,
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
    expect(view.launch()).toEqual({ kind: "saved", settings: saved });
    await expect(readdir(root)).resolves.toEqual(["config.json"]);
  });

  it("makes no document of a first run and shows the core's own", async () => {
    const { view, root } = await service();
    // No state directory yet is a first run too.
    const absent = await service({}, path.join(root, "absent"));
    for (const first of [view, absent.view]) {
      expect(first.launch()).toEqual({ kind: "absent" });
      expect(first.snapshot()).toEqual({
        status: "error",
        error: "SETTINGS_NOT_FOUND",
      });
    }
    await expect(readdir(root)).resolves.toEqual([]);
    const host = core(() => done);
    view.attachDocuments(host.link);
    const made = firstSettings("00000000-0000-4000-8000-000000000009");
    host.show({ document: made });
    expect(shown(view)).toEqual(made);
  });

  it("shows the core's fault over a first document it did not make", async () => {
    const { view } = await service();
    const host = core(() => done);
    view.attachDocuments(host.link);
    host.show({ error: "SETTINGS_READ_FAILED" });
    expect(view.snapshot()).toEqual({
      status: "error",
      error: "SETTINGS_READ_FAILED",
    });
  });

  it("shows why a file cannot be read", async () => {
    const root = await directory();
    await writeFile(path.join(root, "config.json"), "{", { mode: 0o600 });
    const { view } = await service({}, root);
    expect(view.snapshot()).toMatchObject({ status: "error" });
    expect(view.launch()).toEqual({ kind: "fault", code: "SETTINGS_CORRUPT" });
  });

  it("refuses every change and keeps what it showed", async () => {
    const { view } = await service();
    const before = view.snapshot();
    for (const result of [
      await view.updateGeneral({}),
      await view.markSetupVisited("verify"),
    ])
      expect(result).toEqual({
        ok: false,
        error: "SETTINGS_UNAVAILABLE",
        snapshot: before,
      });
  });
});

describe("access that a change may have left", () => {
  const open = (kind: string, input: object) => ({
    kind,
    now: at,
    input: JSON.stringify(input),
  });
  async function withheld(...changes: ReturnType<typeof open>[]) {
    const h = await attached(undefined, { unanswered: () => changes });
    const document = guidedSettingsFixture();
    const [folder] = document.computer.workspaces;
    folder!.access = "write";
    h.show({ document, withheld: true });
    return { ...h, document };
  }
  const { workspaceId, label } =
    guidedSettingsFixture().computer.workspaces[0]!;

  it("is said before what asks for a restart, which would give it back", async () => {
    const h = await withheld();
    h.show({
      document: h.document,
      held: "SETTINGS_SAVED_ACCESS_HELD",
      withheld: true,
    });
    expect(h.view.snapshot()).toMatchObject({
      accessHeld: "SETTINGS_CHANGE_NOT_SAVED",
    });
    h.show({ document: h.document, held: "SETTINGS_SAVED_ACCESS_HELD" });
    expect(h.view.snapshot()).toMatchObject({
      accessHeld: "SETTINGS_SAVED_ACCESS_HELD",
    });
  });

  it.each([
    ["a folder", [open("remove", { workspaceId })], "folder"],
    [
      "a folder that was to be read only before",
      [
        open("access", { workspaceId, access: "read" }),
        open("remove", { workspaceId }),
        open("access", { workspaceId, access: "read" }),
      ],
      "folder",
    ],
    [
      "writing",
      [
        open("rename", { name: "a" }),
        open("access", { workspaceId, access: "read" }),
      ],
      "writing",
    ],
  ])("names %s where that is all", async (_name, changes, allowed) => {
    const h = await withheld(...changes);
    expect(h.view.snapshot()).toMatchObject({
      accessStays: { allowed, folder: label },
    });
    // Nothing is said once Go withholds nothing.
    h.show({ document: h.document });
    expect(h.view.snapshot()).not.toHaveProperty("accessStays");
  });

  it.each([
    ["no change is known", []],
    ["the folder is gone", [open("remove", { workspaceId: "gone" })]],
    [
      "another kind is among them",
      [open("remove", { workspaceId }), open("commands", { commands: "none" })],
    ],
    ["it gave more", [open("access", { workspaceId, access: "write" })]],
    ["it cannot be read", [{ kind: "remove", now: at, input: "{" }]],
  ])("names nothing where %s", async (_name, changes) => {
    const h = await withheld(...changes);
    const snapshot = h.view.snapshot();
    expect(snapshot).toMatchObject({ accessHeld: "SETTINGS_CHANGE_NOT_SAVED" });
    expect(snapshot).not.toHaveProperty("accessStays");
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

  it("has Go show what it wrote, and nothing to show before a core", async () => {
    const { view } = await service();
    await expect(view.refresh()).resolves.toBeUndefined();
    const h = await attached();
    await h.view.refresh();
    expect(h.link.refresh).toHaveBeenCalledOnce();
  });

  it("asks Go for the settled state, and has none before a core", async () => {
    const { view } = await service();
    await expect(view.settled()).resolves.toBe(false);
    const h = await attached();
    h.link.settled.mockResolvedValueOnce(false);
    await expect(h.view.settled()).resolves.toBe(false);
    await expect(h.view.settled()).resolves.toBe(true);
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
    [
      { status: "refused", code: "SETTINGS_WRITE_FAILED" },
      "SETTINGS_NOT_SAVED",
    ],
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
    await expect(h.view.captureLiveAttachment()).resolves.toMatchObject({
      ok: false,
      error,
    });
    expect(h.link.change).toHaveBeenCalledOnce();
  });

  it.each<[CustodyReply, Exclude<keyof CustodyCalls, "confirm">, string]>([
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
    [
      { status: "refused", code: "SETTINGS_WRITE_FAILED" },
      "settle",
      "SETTINGS_NOT_SAVED",
    ],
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

  // A check that is confirmed was sent, so nothing about it is a refusal.
  it.each<[CustodyReply, string]>([
    [
      {
        status: "unknown",
        code: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
      },
      "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    ],
    [
      { status: "unknown", code: "SETTINGS_WRITE_FAILED" },
      "SETTINGS_WRITE_FAILED",
    ],
    [{ status: "unknown" }, "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"],
    [
      { status: "refused", code: "SETTINGS_UNAVAILABLE" },
      "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    ],
    [{ status: "refused" }, "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"],
  ])(
    "reads %j to the end of a check as %s, asked once",
    async (reply, error) => {
      const h = await attached();
      h.link.custody.mockResolvedValueOnce(reply);
      await expect(h.view.confirm({} as never)).resolves.toEqual({
        result: { ok: false, error, snapshot: h.view.snapshot() },
        answer: reply,
      });
      expect(h.link.custody).toHaveBeenCalledOnce();
    },
  );

  it("says no refusal of a check where no core is there to end it", async () => {
    const { view } = await service();
    await expect(view.confirm({} as never)).resolves.toMatchObject({
      result: {
        ok: false,
        error: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
      },
    });
  });

  it("saves a change while the end of a check is waited for", async () => {
    const h = await attached();
    let end = (_reply: CustodyReply) => {};
    h.link.custody.mockImplementationOnce(
      () => new Promise((resolve) => (end = resolve)),
    );
    let ended = false;
    const waiting = h.view.confirm({} as never).finally(() => (ended = true));
    await expect(h.view.captureLiveAttachment()).resolves.toMatchObject({
      ok: true,
    });
    await expect(h.view.custody("settle", {})).resolves.toMatchObject({
      result: { ok: true },
    });
    expect(ended).toBe(false);
    end(done);
    await expect(waiting).resolves.toMatchObject({ result: { ok: true } });
  });

  it("is asked one change at a time, in the callers' order", async () => {
    const waiting: ((reply: SettingsReply) => void)[] = [];
    const h = await attached(
      () => new Promise<SettingsReply>((resolve) => waiting.push(resolve)),
    );
    const first = h.view.markSetupVisited("a");
    const second = h.view.markSetupVisited("b");
    await vi.waitFor(() => expect(waiting).toHaveLength(1));
    expect(h.link.change).toHaveBeenCalledOnce();
    waiting[0]!(done);
    await first;
    await vi.waitFor(() => expect(waiting).toHaveLength(2));
    waiting[1]!(done);
    await second;
    expect(h.asked().map((call) => call.input)).toEqual([
      { step: "a" },
      { step: "b" },
    ]);
  });
});

describe("the link of a core started in place of a lost one", () => {
  const revised = (revision: number) => ({
    ...guidedSettingsFixture(),
    revision,
  });

  it("is asked and shown from then on, and the old one no more", async () => {
    const h = await service();
    const old = core(() => done);
    const announced = vi.fn();
    h.view.attachDocuments(old.link, announced);
    old.show({ document: revised(3) });
    const next = core(() => done);
    const told = vi.fn();
    await h.view.replaceDocuments(next.link, told);
    // Until the new core shows its own, the last document stays.
    expect(shown(h.view).revision).toBe(3);
    next.show({ document: revised(5) });
    next.announce();
    old.show({ document: revised(9) });
    old.announce();
    expect(shown(h.view).revision).toBe(5);
    expect(announced).not.toHaveBeenCalled();
    expect(told).toHaveBeenCalledOnce();
    await h.view.updateGeneral({});
    expect(old.link.change).not.toHaveBeenCalled();
    expect(next.link.change).toHaveBeenCalledOnce();
  });

  it("leaves a change under way unknown and never sends it again", async () => {
    let answer!: (reply: SettingsReply) => void;
    const h = await attached(
      () => new Promise<SettingsReply>((resolve) => (answer = resolve)),
    );
    const change = h.view.updateGeneral({});
    await vi.waitFor(() => expect(h.link.change).toHaveBeenCalled());
    const next = core(() => done);
    const replaced = h.view.replaceDocuments(next.link);
    answer({ status: "unknown" });
    await expect(change).resolves.toMatchObject({
      ok: false,
      error: "SETTINGS_WRITE_FAILED",
    });
    await replaced;
    expect(next.link.change).not.toHaveBeenCalled();
    expect(h.link.change).toHaveBeenCalledOnce();
  });
});

describe("the requests", () => {
  it.each<
    [string, (s: ProductConfigurationService) => Promise<unknown>, object]
  >([
    ["capture", (s) => s.captureLiveAttachment(), {}],
    ["general", (s) => s.updateGeneral({ a: 1 }), { a: 1 }],
    ["selectClient", (s) => s.recordSecureMcpTunnelClient({ a: 1 }), { a: 1 }],
    ["selectApp", (s) => s.selectSecureMcpChatGptApp({ a: 1 }), { a: 1 }],
    [
      "observeChatGpt",
      (s) => s.recordChatGptObservation({ state: "signed_out" }),
      { observation: { state: "signed_out" }, preserve: false },
    ],
    ["visitStep", (s) => s.markSetupVisited("verify"), { step: "verify" }],
  ])("asks Go for %s", async (kind, ask, input) => {
    const h = await attached();
    await ask(h.view);
    expect(h.asked()).toEqual([{ kind, input }]);
  });

  it("asks Go for a Finish with the sign-in of that moment and judges nothing", async () => {
    const h = await attached();
    const journey = { currentStep: "connect", dismissed: true };
    const unfinished = guidedSettingsFixture();
    unfinished.setup.journey.dismissed = false;
    h.show({ document: unfinished });
    const seen = {
      state: "signed_out",
      binding: { documentGeneration: 1, sequence: 2 },
      check: null,
    } as const;
    await h.view.setSetupJourney(journey, () => seen);
    await h.view.setSetupJourney(journey, () => {
      throw new Error("lost");
    });
    await h.view.setSetupJourney({ currentStep: "computer", dismissed: false });
    expect(h.asked()).toEqual([
      { kind: "journey", input: { ...journey, signIn: seen } },
      { kind: "journey", input: { ...journey, signIn: null } },
      {
        kind: "journey",
        input: { currentStep: "computer", dismissed: false, signIn: null },
      },
    ]);
  });

  it.each([
    [{ status: "refused", code: "SETUP_INCOMPLETE" }, "SETUP_INCOMPLETE"],
    // The setup may be finished: a lost answer is no refusal and no Finish.
    [{ status: "unknown" }, "SETTINGS_WRITE_FAILED"],
  ] as const)("shows the answer %j to a Finish", async (reply, error) => {
    const h = await attached(() => reply);
    await expect(
      h.view.setSetupJourney({ currentStep: "connect", dismissed: true }),
    ).resolves.toMatchObject({ ok: false, error });
    expect(h.link.change).toHaveBeenCalledOnce();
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
