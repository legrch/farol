import { describe, expect, it, vi } from "vitest";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationSnapshot,
} from "../../../src/pkg/product-settings/contract";
import { guidedSettingsFixture } from "../../../tests/fixtures/guided-onboarding";
import { validate, type Json } from "../bridge/wire";
import {
  askFolderWithdrawal,
  createFolderCommands,
  type FolderCommand,
} from "./folder";

// The desktop's side of the folder commands over a scripted link to Go and no
// real dialog. What Go judges is tested in Go; the whole path over a real core
// is in tests/integration.

const settings = guidedSettingsFixture();
const workspaceId = settings.computer.workspaces[0]!.workspaceId;
const root = settings.computer.workspaces[0]!.root;
const operationId = "00000000-0000-4000-8000-0000000000aa";
const snapshot: ProductConfigurationSnapshot = { status: "ready", settings };

type Reply = {
  status: "done" | "refused" | "unknown";
  code?: string;
  answer?: Record<string, unknown>;
  unrun?: true;
  gone?: true;
};

const done = (answer: Record<string, unknown> = {}): Reply => ({
  status: "done",
  answer: { status: "done", ...answer },
});

const mutation = {
  operationId,
  workspaceId,
  relativePath: "note.md",
  operation: "edit",
  bytes: "6",
  replacements: 1,
  beforeSHA256: "a".repeat(64),
  afterSHA256: "b".repeat(64),
  resultRetention: "durable",
  redelivered: false,
};

const preview = {
  operationId,
  workspaceId,
  relativePath: "note.md",
  bytes: "7",
  beforeSHA256: "a".repeat(64),
  expiresAt: "2026-12-01T00:00:00.000Z",
};

function fixture(replies: Record<string, Reply | Reply[]> = {}) {
  const state = {
    served: true,
    agent: false,
    editing: false,
    fence: null as "AUTHORITY_CHANGE_IN_PROGRESS" | null,
    previewed: null as { operationId: string } | null,
    selected: "cancelled" as
      | "cancelled"
      | "invalid"
      | {
          root: string;
          label: string;
          rootIdentity: { device: string; inode: string };
        },
    file: { path: "/approved/note.md" } as
      { path: string } | "cancelled" | "invalid",
  };
  const asked: { name: string; body: Record<string, unknown> }[] = [];
  const log: string[] = [];
  const shapes: string[] = [];
  const waits: number[] = [];
  const link = {
    ask: vi.fn(
      async (
        method: string,
        body: Json,
        shape: Readonly<{ body: string; answer: string }>,
        call: Readonly<{ timeoutMs: number }>,
      ) => {
        waits.push(call.timeoutMs);
        const name = method.replace("computer.folder.", "");
        asked.push({ name, body: body as Record<string, unknown> });
        log.push(name);
        if (!validate(shape.body, body)) shapes.push(name);
        const reply = replies[name];
        return (
          (Array.isArray(reply) ? reply.shift() : reply) ?? {
            status: "done" as const,
            answer: { status: "done" },
          }
        );
      },
    ),
  };
  const pickedWorkspaceFile = vi.fn(async () => state.file);
  const selectedWorkspace = vi.fn(async () => state.selected);
  const commands = createFolderCommands({
    configuration: () => ({ snapshot: () => snapshot }),
    // As the product's: a code outside the closed set of results throws.
    configurationFailure: (error) =>
      ProductConfigurationResultSchema.parse({ ok: false, error, snapshot }),
    folderLink: () => (state.served ? (link as never) : null),
    // A change of the authority is one call of its own; see host/authority.
    authority: {
      change: async (command, effect) => {
        if (!state.served)
          return { status: "refused", code: "SETTINGS_UNAVAILABLE" };
        asked.push({ name: command.kind, body: { ...effect } });
        return (replies.change ?? { status: "done", answer: {} }) as never;
      },
    },
    codexAgentOperationActive: () => state.agent,
    desktopAdmission: {
      occupied: (kind) => kind === "workspace-mutation" && state.editing,
      reserveAdmitted: (kind) => {
        log.push(`reserve:${kind}`);
        state.editing = true;
        return {
          refusal: async () => state.fence,
          release: () => {
            log.push("release");
            state.editing = false;
          },
        };
      },
    },
    runtime: () => ({ identity: "runtime:build" }),
    selectedWorkspace,
    pickedWorkspaceFile,
    getPreviewedEdit: () => state.previewed,
    setPreviewedEdit: (value) => {
      state.previewed = value;
    },
  });
  return {
    state,
    asked,
    log,
    // Names of requests the wire would not carry.
    shapes,
    waits,
    selectedWorkspace,
    pickedWorkspaceFile,
    commands,
    run: (command: FolderCommand) => commands.configureAdmittedFolder(command),
  };
}

const apply: FolderCommand = {
  kind: "computer.apply-workspace-edit",
  operationId,
  oldText: "before",
  newText: "after",
};

// Every command, what the window reads where its answer is lost, and how often
// Go is asked before that.
const commands: [FolderCommand, string][] = [
  [{ kind: "computer.choose-workspace" }, "SETTINGS_UNAVAILABLE"],
  [
    { kind: "computer.add-workspace", selectionId: operationId },
    "SETTINGS_WRITE_FAILED",
  ],
  [{ kind: "computer.check-folder", workspaceId }, "SETTINGS_WRITE_FAILED"],
  [{ kind: "computer.verify-workspace", workspaceId }, "SETTINGS_WRITE_FAILED"],
  [
    { kind: "computer.list-workspace", workspaceId, relativePath: "." },
    "WORKSPACE_READ_FAILED",
  ],
  [
    {
      kind: "computer.search-workspace",
      workspaceId,
      relativePath: ".",
      pattern: "x",
    },
    "WORKSPACE_READ_FAILED",
  ],
  [
    { kind: "computer.prepare-workspace-edit", workspaceId },
    "SETTINGS_UNAVAILABLE",
  ],
  [apply, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"],
  [
    { kind: "computer.observe-workspace-edit", operationId },
    "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  ],
  [
    { kind: "computer.ack-workspace-edit", operationId },
    "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  ],
  [
    { kind: "computer.cancel-workspace-edit", operationId },
    "SETTINGS_UNAVAILABLE",
  ],
];

const everyName = [
  "change",
  "discard",
  "pick",
  "check",
  "list",
  "search",
  "prepare",
  "preview",
  "apply",
  "observe",
  "acknowledge",
  "cancel",
];

const every = (reply: Reply) =>
  Object.fromEntries(everyName.map((name) => [name, reply]));

describe("a folder command", () => {
  it("reads a write Go refused as not saved", async () => {
    const f = fixture(
      every({ status: "refused", code: "SETTINGS_WRITE_FAILED" }),
    );
    await expect(
      f.run({ kind: "computer.check-folder", workspaceId }),
    ).resolves.toMatchObject({ ok: false, error: "SETTINGS_NOT_SAVED" });
  });

  it.each(commands)(
    "%o is asked once when its answer is lost",
    async (command, code) => {
      const f = fixture(every({ status: "unknown" }));
      await expect(f.run(command)).resolves.toMatchObject({
        ok: false,
        error: code,
      });
      expect(f.asked).toHaveLength(1);
      expect(f.shapes).toEqual([]);
    },
  );

  it.each(commands)("%o does nothing without a core", async (command) => {
    const f = fixture();
    f.state.served = false;
    await expect(f.run(command)).resolves.toMatchObject({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
    });
    expect(f.asked).toEqual([]);
    expect(f.selectedWorkspace).not.toHaveBeenCalled();
    expect(f.pickedWorkspaceFile).not.toHaveBeenCalled();
  });

  it("shows Go's code, and a code the window has none for as unavailable", async () => {
    const f = fixture({
      check: [
        { status: "refused", code: "WORKSPACE_NOT_FOUND" },
        { status: "refused", code: "a_new_code" },
        { status: "unknown", code: "a_new_code" },
      ],
    });
    const check = () => f.run({ kind: "computer.check-folder", workspaceId });
    await expect(check()).resolves.toMatchObject({
      error: "WORKSPACE_NOT_FOUND",
    });
    await expect(check()).resolves.toMatchObject({
      error: "SETTINGS_UNAVAILABLE",
    });
    await expect(check()).resolves.toMatchObject({
      error: "SETTINGS_WRITE_FAILED",
    });
  });
});

describe("choosing a folder", () => {
  it("drops the old pick before the picker and passes Go what was chosen", async () => {
    const f = fixture({
      pick: done({ selectionId: operationId, displayPath: "/work" }),
    });
    f.state.selected = {
      root: "/work",
      label: "work",
      rootIdentity: { device: "1", inode: "2" },
    };
    await expect(
      f.run({ kind: "computer.choose-workspace" }),
    ).resolves.toMatchObject({
      ok: true,
      evidence: {
        kind: "computer.workspace-pick",
        selectionId: operationId,
        displayPath: "/work",
      },
    });
    expect(f.asked).toEqual([
      { name: "discard", body: {} },
      {
        name: "pick",
        body: {
          picked: {
            answer: "chosen",
            root: "/work",
            label: "work",
            identity: { device: "1", inode: "2" },
          },
        },
      },
    ]);
  });

  it("adds by the pick Go keeps, or by a folder chosen at the add", async () => {
    const f = fixture({ change: done({ workspaceId }) });
    await f.run({
      kind: "computer.add-workspace",
      selectionId: operationId,
      access: "write",
    });
    expect(f.selectedWorkspace).not.toHaveBeenCalled();
    await f.run({ kind: "computer.add-workspace" });
    expect(f.asked.map((call) => call.body)).toEqual([
      { add: { selectionId: operationId, access: "write" } },
      { add: { picked: { answer: "cancelled" } } },
    ]);
  });

  it("opens no picker for an add an Agent would refuse", async () => {
    const f = fixture();
    f.state.agent = true;
    await expect(
      f.run({ kind: "computer.add-workspace" }),
    ).resolves.toMatchObject({ error: "CODEX_HOST_TASK_IN_PROGRESS" });
    expect(f.selectedWorkspace).not.toHaveBeenCalled();
    expect(f.asked).toEqual([]);
  });
});

describe("a folder check", () => {
  it("shows what Go found, and passes the check and its revision", async () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const f = fixture({
      change: done({ writableByOthers: true, drift: "device-renumbered" }),
    });
    await expect(
      f.run({
        kind: "computer.verify-workspace",
        workspaceId,
        checkId: operationId,
        expectedRevision: 9,
      }),
    ).resolves.toMatchObject({
      ok: true,
      evidence: {
        kind: "computer.workspace-inspection",
        workspaceId,
        writableByOthers: true,
      },
    });
    expect(f.asked).toEqual([
      {
        name: "computer.verify-workspace",
        body: {
          verify: {
            workspaceId,
            checkId: operationId,
            expectedRevision: "9",
            runtime: "runtime:build",
          },
        },
      },
    ]);
    expect(warn).toHaveBeenCalledExactlyOnceWith(
      `FAROL_WORKSPACE_ROOT_OBSERVED:${JSON.stringify({ drift: "device-renumbered" })}`,
    );
    warn.mockRestore();
  });

  it("asks nothing for a check of a saved mark, which is Go's own", async () => {
    const f = fixture();
    await expect(
      f.run({
        kind: "computer.verify-workspace",
        workspaceId,
        confirms: { rootIdentity: { device: "1", inode: "2" } },
      }),
    ).resolves.toMatchObject({ ok: false, error: "SETTINGS_INPUT_INVALID" });
    expect(f.asked).toEqual([]);
  });

  it("is no success where Go names what it could not record", async () => {
    const f = fixture({
      change: {
        status: "done",
        code: "WORKSPACE_VERIFICATION_FAILED",
        answer: { status: "done", code: "WORKSPACE_VERIFICATION_FAILED" },
      },
    });
    await expect(
      f.run({ kind: "computer.verify-workspace", workspaceId }),
    ).resolves.toMatchObject({
      ok: false,
      error: "WORKSPACE_VERIFICATION_FAILED",
    });
  });
});

describe("a folder command saved over access that is held", () => {
  const caveat = "SETTINGS_SAVED_ACCESS_HELD";
  const held: Reply = {
    status: "done",
    code: caveat,
    answer: { status: "done", code: caveat, workspaceId },
  };

  // Also what a check answers where it failed and withdrew the folder's
  // evidence, so nothing claims an inspection beside it.
  it("is saved with its caveat: a check, a verification and an add", async () => {
    const f = fixture({ change: held, check: held });
    const verified = await f.run({
      kind: "computer.verify-workspace",
      workspaceId,
    });
    expect(verified).toMatchObject({ ok: true, caveat });
    expect(verified).not.toHaveProperty("evidence");
    await expect(
      f.run({ kind: "computer.check-folder", workspaceId }),
    ).resolves.toMatchObject({ ok: true, caveat });
    await expect(
      f.run({ kind: "computer.add-workspace", selectionId: operationId }),
    ).resolves.toMatchObject({
      ok: true,
      caveat,
      evidence: { kind: "computer.workspace-selection", workspaceId },
    });
  });
});

describe("reading a folder", () => {
  it("shows the entries and matches Go names", async () => {
    const f = fixture({
      list: done({ entries: ["a", "b/"], truncated: true }),
      search: done({
        matches: [{ path: "a", line: "3", text: "x", truncated: false }],
        resultLimited: false,
        scanLimited: true,
      }),
    });
    await expect(
      f.run({
        kind: "computer.list-workspace",
        workspaceId,
        relativePath: ".",
      }),
    ).resolves.toMatchObject({
      evidence: { entries: ["a", "b/"], truncated: true },
    });
    await expect(
      f.run({
        kind: "computer.search-workspace",
        workspaceId,
        relativePath: ".",
        pattern: "x",
      }),
    ).resolves.toMatchObject({
      evidence: {
        matches: [{ path: "a", line: 3, text: "x", truncated: false }],
        scanLimited: true,
      },
    });
  });
});

describe("a guarded edit", () => {
  const prepare: FolderCommand = {
    kind: "computer.prepare-workspace-edit",
    workspaceId,
  };

  it("shows the preview Go keeps without opening a picker", async () => {
    const f = fixture({ prepare: done({ preview }) });
    await expect(f.run(prepare)).resolves.toMatchObject({
      evidence: {
        kind: "computer.workspace-edit-preview",
        operationId,
        bytes: 7,
      },
    });
    expect(f.pickedWorkspaceFile).not.toHaveBeenCalled();
    expect(f.state.previewed).toEqual({ operationId });
  });

  it.each([
    [{ path: "/approved/note.md" } as const, "chosen"],
    ["cancelled" as const, "cancelled"],
  ])("asks Go about the file picked as %o", async (file, answer) => {
    const f = fixture({ preview: done({ preview }) });
    f.state.file = file;
    f.state.previewed = { operationId: "stale" };
    await f.run(prepare);
    expect(f.pickedWorkspaceFile).toHaveBeenCalledExactlyOnceWith(
      root,
      expect.objectContaining({ buttonLabel: "Review Edit" }),
    );
    expect(f.asked[1]).toEqual({
      name: "preview",
      body: {
        workspaceId,
        answer,
        ...(typeof file === "string" ? {} : { path: file.path }),
      },
    });
    expect(f.shapes).toEqual([]);
  });

  it.each<[string, Reply]>([
    ["is shown", done({ mutation })],
    ["is lost", { status: "unknown" }],
    ["is refused", { status: "refused", code: "WORKSPACE_PREVIEW_EXPIRED" }],
  ])(
    "holds the desktop's reservation until its outcome %s",
    async (_name, reply) => {
      const f = fixture({ apply: reply });
      f.state.previewed = { operationId };
      await f.run(apply);
      expect(f.log).toEqual(["reserve:workspace-mutation", "apply", "release"]);
      expect(f.state.previewed).toBeNull();
      expect(f.shapes).toEqual([]);
    },
  );

  it("asks nothing beside another edit of this window, and keeps the preview", async () => {
    const f = fixture();
    f.state.editing = true;
    f.state.previewed = { operationId };
    await expect(f.run(apply)).resolves.toMatchObject({
      error: "WORKSPACE_MUTATION_IN_PROGRESS",
    });
    expect(f.log).toEqual([]);
    expect(f.state.previewed).toEqual({ operationId });
  });

  it("shows the outcome of an edit, observed and acknowledged by its operation", async () => {
    const f = fixture({
      apply: done({ mutation }),
      observe: done({ mutation: { ...mutation, redelivered: true } }),
    });
    await expect(f.run(apply)).resolves.toMatchObject({
      evidence: {
        kind: "computer.workspace-mutation",
        bytes: 6,
        beforeSha256: "a".repeat(64),
        afterSha256: "b".repeat(64),
        redelivered: false,
      },
    });
    await expect(
      f.run({ kind: "computer.observe-workspace-edit", operationId }),
    ).resolves.toMatchObject({ evidence: { redelivered: true } });
    await expect(
      f.run({ kind: "computer.ack-workspace-edit", operationId }),
    ).resolves.toMatchObject({ ok: true });
    expect(f.shapes).toEqual([]);
  });

  it("waits for an edit longer than the deadline it gives Go", async () => {
    vi.spyOn(Date, "now").mockReturnValue(1_000_000);
    const f = fixture({ apply: done({ mutation }) });
    await f.run(apply);
    expect(f.asked[0]!.body.deadlineMillis).toBe(String(1_000_000 + 14_000));
    expect(f.waits).toEqual([30_000]);
    vi.restoreAllMocks();
  });

  const unrun: Reply = {
    status: "refused",
    code: "SETTINGS_UNAVAILABLE",
    unrun: true,
  };

  it.each<[string, Reply | null]>([
    ["never reached Go", unrun],
    ["had no core to go to", null],
  ])("keeps the preview of an edit that %s", async (_name, reply) => {
    const f = fixture(reply ? { apply: reply } : {});
    f.state.served = reply !== null;
    f.state.previewed = { operationId };
    await expect(f.run(apply)).resolves.toMatchObject({
      error: "SETTINGS_UNAVAILABLE",
    });
    expect(f.state.previewed).toEqual({ operationId });
  });

  const cancel: FolderCommand = {
    kind: "computer.cancel-workspace-edit",
    operationId,
  };

  it.each<[string, Reply | null]>([
    [
      "Go keeps none",
      { status: "refused", code: "WORKSPACE_MUTATION_PREVIEW_NOT_FOUND" },
    ],
    ["there is no core", null],
    ["the core is gone", { ...unrun, gone: true }],
    ["the core went during the call", { status: "unknown", gone: true }],
  ])("forgets the cancelled preview when %s", async (_name, reply) => {
    const f = fixture(reply ? { cancel: reply } : {});
    f.state.served = reply !== null;
    f.state.previewed = { operationId };
    await expect(f.run(cancel)).resolves.toMatchObject({ ok: false });
    expect(f.state.previewed).toBeNull();
  });

  it.each<[string, Reply]>([
    ["found the core busy", unrun],
    ["lost its answer", { status: "unknown" }],
  ])("keeps the preview of a cancel that %s", async (_name, reply) => {
    const f = fixture({ cancel: reply });
    f.state.previewed = { operationId };
    await f.run(cancel);
    expect(f.state.previewed).toEqual({ operationId });
  });

  it("forgets the preview the owner cancels", async () => {
    const f = fixture();
    f.state.previewed = { operationId };
    await f.run({ kind: "computer.cancel-workspace-edit", operationId });
    expect(f.state.previewed).toBeNull();
  });
});

describe("asking the launch check", () => {
  const unrun = {
    status: "refused" as const,
    code: "SETTINGS_UNAVAILABLE",
    unrun: true as const,
  };
  const settled = { status: "done" as const, answer: { status: "done" } };

  async function launch(
    replies: unknown[],
    linked: () => boolean = () => true,
  ) {
    vi.useFakeTimers();
    const ask = vi.fn(async () => replies.shift() ?? unrun);
    const link = { ask } as never;
    const reply = askFolderWithdrawal(() => (linked() ? link : null));
    await vi.runAllTimersAsync();
    vi.useRealTimers();
    return { reply: await reply, ask };
  }

  it("asks again where the call never reached Go", async () => {
    const got = await launch([unrun, unrun, settled]);
    expect(got.reply).toEqual(settled);
    expect(got.ask).toHaveBeenCalledTimes(3);
  });

  it("gives up after five tries", async () => {
    const got = await launch([]);
    expect(got.reply).toEqual(unrun);
    expect(got.ask).toHaveBeenCalledTimes(5);
  });

  it.each([
    { status: "unknown" },
    { status: "refused", code: "CONNECTOR_STOP_REQUIRED" },
    settled,
  ])("asks once when the answer is %o", async (answer) => {
    const got = await launch([answer]);
    expect(got.reply).toEqual(answer);
    expect(got.ask).toHaveBeenCalledTimes(1);
  });

  it("waits for a core that is not there yet", async () => {
    let looked = 0;
    const got = await launch([settled], () => (looked += 1) > 2);
    expect(got.reply).toEqual(settled);
    expect(got.ask).toHaveBeenCalledTimes(1);
  });
});
