import { describe, expect, it, vi } from "vitest";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationSnapshot,
} from "../../ipc/configuration/contract";
import { configurationEffect } from "../../ipc/configuration/result";
import { guidedSettingsFixture } from "../../../../tests/fixtures/guided-onboarding";
import { validate, type Json } from "../../bridge/wire";
import { createDesktopAuthority } from "../../host/computer/authority";
import { createFolderCommands, type FolderCommand } from "./folder";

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
    refresh: vi.fn(async () => {
      log.push("refresh");
    }),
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
  const authority = createDesktopAuthority({
    link: () => (state.served ? (link as never) : null),
    facts: { changed: async () => true },
    warn: () => undefined,
  });
  const commands = createFolderCommands({
    configuration: () => ({ snapshot: () => snapshot }),
    // As the product's: a code outside the closed set of results throws.
    configurationFailure: (error) =>
      ProductConfigurationResultSchema.parse({ ok: false, error, snapshot }),
    folderLink: () => (state.served ? (link as never) : null),
    // A change of the authority is one call of its own; see host/computer/authority.
    authority: {
      guide: authority.guide,
      change: async (command, effect) => {
        if (!state.served)
          return { status: "refused", code: "SETTINGS_UNAVAILABLE" };
        asked.push({ name: command.kind, body: { ...effect } });
        return (replies.change ?? { status: "done", answer: {} }) as never;
      },
    },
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
    selectedWorkspace,
    pickedWorkspaceFile,
    getPreviewedEdit: () => state.previewed,
    setPreviewedEdit: (value) => {
      state.previewed = value;
    },
  });
  return {
    state,
    authority,
    asked,
    log,
    link,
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
      f.run({ kind: "computer.choose-workspace" }),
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
      discard: [
        { status: "refused", code: "WORKSPACE_NOT_FOUND" },
        { status: "refused", code: "a_new_code" },
        { status: "unknown", code: "a_new_code" },
      ],
    });
    const choose = () => f.run({ kind: "computer.choose-workspace" });
    await expect(choose()).resolves.toMatchObject({
      error: "WORKSPACE_NOT_FOUND",
    });
    await expect(choose()).resolves.toMatchObject({
      error: "SETTINGS_UNAVAILABLE",
    });
    await expect(choose()).resolves.toMatchObject({
      error: "SETTINGS_UNAVAILABLE",
    });
  });
});

describe("one guided folder change", () => {
  const command: Extract<FolderCommand, { kind: "computer.guide-folder" }> = {
    kind: "computer.guide-folder",
    operationId,
    workspaceId,
    generation: 7,
    connectorGeneration: 3,
    folderIds: [workspaceId],
    buildId: "a".repeat(64),
    credential: "missing",
    gitHistoryApproved: false,
  };
  const answer = {
    operationId,
    workspaceId,
    reconnected: false,
    leftStopped: false,
    saved: false,
  };

  it.each([
    ["access", "SETTINGS_CHANGE_NOT_SAVED"],
    ["commands", "SETTINGS_CHANGE_NOT_SAVED"],
    ["policy", "SETTINGS_CHANGE_NOT_SAVED"],
    ["git", "SETTINGS_CHANGE_NOT_SAVED"],
    ["verify", "SETTINGS_NOT_SAVED_FOLDER_SAVED"],
    ["check", "SETTINGS_NOT_SAVED_FOLDER_SAVED"],
  ])("reports exactly what was saved at %s", async (step, error) => {
    const code = "SETTINGS_WRITE_FAILED";
    const f = fixture({
      guide: {
        status: "done",
        code,
        answer: { ...answer, status: "done", state: "failed", step, code },
      },
    });
    const result = await f.run(command);
    expect(ProductConfigurationResultSchema.parse(result)).toMatchObject({
      ok: false,
      error,
      guide: { operationId, state: "failed", step, code },
    });
  });

  const full = {
    ...command,
    commands: "full" as const,
    previousCommands: "none" as const,
    commandGeneration: 0,
    gitHistoryApproved: undefined,
  };
  it.each([
    ["a refused check", "failed", "check", "PROCESS_UNAVAILABLE", "refused"],
    [
      "a lost verification",
      "unknown",
      "verify",
      "SETTINGS_WRITE_FAILED",
      "unknown",
    ],
    [
      "a changed scope",
      "changed",
      "check",
      "WORKSPACE_ROOT_CHANGED",
      "refused",
    ],
    ["a failed start", "failed", "start", "CONNECTOR_START_FAILED", "refused"],
  ] as const)(
    "never calls a saved Full unchanged after %s",
    async (_name, state, step, code, effect) => {
      const reply = {
        status: "done" as const,
        code,
        answer: { ...answer, status: "done", state, step, code, saved: true },
      };
      const f = fixture({ guide: reply, "guide.observe": reply });
      const told = {
        ok: false,
        error: "SETTINGS_SAVED_NOT_RESTORED",
        guide: { state, step, code },
      };
      const first = ProductConfigurationResultSchema.parse(await f.run(full));
      expect(first).toMatchObject(told);
      expect(configurationEffect(first)).toBe(effect);
      // A fresh window knows only what the observation says.
      const fresh = fixture({ "guide.observe": reply });
      await expect(
        fresh.run({
          kind: "computer.guide-folder",
          observe: true,
          operationId,
          workspaceId,
        }),
      ).resolves.toMatchObject(told);
      expect(f.asked.filter(({ name }) => name === "guide")).toHaveLength(1);
    },
  );

  it("keeps the ordinary reason for a Full that was not written", async () => {
    const code = "SETTINGS_WRITE_FAILED";
    const f = fixture({
      guide: {
        status: "done",
        code,
        answer: {
          ...answer,
          status: "done",
          state: "unknown",
          step: "commands",
          code,
        },
      },
    });
    await expect(f.run(full)).resolves.toMatchObject({ error: code });
  });

  it("keeps the operation receipt open on loss until a matching read confirms the save", async () => {
    const f = fixture({
      guide: { status: "unknown", gone: true },
      "guide.observe": done({ ...answer, state: "done" }),
    });
    await expect(
      f.run({
        ...command,
        commands: "workspace",
        previousCommands: "none",
        commandGeneration: 7,
      }),
    ).resolves.toMatchObject({
      ok: false,
      error: "SETTINGS_WRITE_FAILED",
    });
    expect(f.authority.unanswered().body.operations).toMatchObject([
      {
        guide: {
          operationId,
          gitHistoryApproved: false,
          previousCommands: "none",
          commandGeneration: "7",
        },
      },
    ]);
    await f.run({
      kind: "computer.guide-folder",
      observe: true,
      operationId,
      workspaceId,
    });
    expect(f.authority.unanswered().body.operations).toMatchObject([
      { receipt: { guide: { operationId, state: "done" } } },
    ]);
    expect(f.log).toEqual(["guide", "refresh", "guide.observe"]);
  });

  it.each(["running", "unknown", "done"])(
    "only reads a %s guide on refresh",
    async (state) => {
      const f = fixture({ "guide.observe": done({ ...answer, state }) });
      const result = await f.run({
        kind: "computer.guide-folder",
        observe: true,
        operationId,
        workspaceId,
      });
      expect(f.log).toEqual(["guide.observe"]);
      expect(f.asked[0]!.body).toEqual({ operationId });
      expect(f.link.ask.mock.calls[0]![3]).toMatchObject({ effect: false });
      if (state === "running") expect(result.guide).toBeUndefined();
      else expect(result.guide).toMatchObject({ operationId, state });
    },
  );

  it("passes the acknowledged change and its pre-change runtime to the guide", async () => {
    const f = fixture({ guide: done({ ...answer, state: "done" }) });
    const continuation = {
      continues: "removal",
      previousRuntime: "b".repeat(64),
    } as const;
    await f.run({ ...command, ...continuation });
    expect(f.asked[0]!.body).toMatchObject(continuation);
    expect(f.shapes).toEqual([]);
  });

  it("observes an uncertain submission on the same core without submitting twice", async () => {
    const f = fixture({
      guide: { status: "unknown" },
      "guide.observe": [
        done({ ...answer, state: "running" }),
        done({ ...answer, state: "done", reconnected: true }),
      ],
    });
    await expect(f.run(command)).resolves.toMatchObject({
      ok: true,
      guide: { operationId, state: "done", reconnected: true },
    });
    expect(f.log).toEqual([
      "guide",
      "guide.observe",
      "guide.observe",
      "refresh",
    ]);
    expect(f.asked[0]!.body).toMatchObject({
      operationId,
      generation: "7",
      connectorGeneration: "3",
      gitHistoryApproved: false,
    });
    expect(f.shapes).toEqual([]);
    expect(f.link.ask.mock.calls[0]![3]).toMatchObject({
      effect: true,
      operationId,
    });
    expect(f.link.ask.mock.calls[1]![3]).toMatchObject({ effect: false });
    expect(f.asked[1]!.body).toEqual({ operationId });
  });

  it("refreshes after a lost observation and reports uncertainty", async () => {
    const f = fixture({
      guide: done({ ...answer, state: "running" }),
      "guide.observe": { status: "unknown" },
    });
    const lost = await f.run(command);
    expect(lost).toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
    expect(lost).not.toHaveProperty("guide");
    expect(f.log).toEqual(["guide", "guide.observe", "refresh"]);
  });

  it("keeps an admission conflict and the engine's stop notice", async () => {
    const code = "AUTHORITY_CHANGE_IN_PROGRESS";
    const f = fixture({
      guide: {
        status: "done",
        code,
        answer: {
          ...answer,
          status: "done",
          state: "busy",
          code,
          leftStopped: true,
        },
      },
    });
    await expect(f.run(command)).resolves.toMatchObject({
      ok: false,
      error: code,
      guide: { operationId, state: "busy", leftStopped: true, code },
    });
    expect(f.log).toEqual(["guide", "refresh"]);
  });

  it("does not observe another operation or a replacement core", async () => {
    for (const guide of [
      done({ ...answer, operationId: "another", state: "done" }),
      { status: "unknown" as const, gone: true as const },
    ]) {
      const f = fixture({ guide });
      const lost = await f.run(command);
      expect(lost).toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
      expect(lost).not.toHaveProperty("guide");
      expect(f.log).toEqual(["guide", "refresh"]);
    }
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
    const f = fixture({ change: done({ workspaceId, revision: "7" }) });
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
});

describe("a folder command saved over access that is held", () => {
  const caveat = "SETTINGS_SAVED_ACCESS_HELD";
  const held: Reply = {
    status: "done",
    code: caveat,
    answer: { status: "done", code: caveat, workspaceId, revision: "7" },
  };

  it.each([undefined, "0", "9007199254740992"])(
    "does not infer an approval revision from settings for %s",
    async (revision) => {
      const f = fixture({ change: done({ workspaceId, revision }) });
      await expect(
        f.run({ kind: "computer.add-workspace", selectionId: operationId }),
      ).resolves.toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
      expect(f.asked).toHaveLength(1);
    },
  );

  it("shows a saved selection with its caveat", async () => {
    const f = fixture({ change: held });
    await expect(
      f.run({ kind: "computer.add-workspace", selectionId: operationId }),
    ).resolves.toMatchObject({
      ok: true,
      caveat,
      evidence: {
        kind: "computer.workspace-selection",
        workspaceId,
        revision: 7,
      },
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
      apply: done({ offered: operationId, mutation }),
      observe: done({
        offered: operationId,
        mutation: { ...mutation, redelivered: true },
      }),
    });
    await expect(f.run(apply)).resolves.toMatchObject({
      offered: operationId,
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
    ).resolves.toMatchObject({
      offered: operationId,
      evidence: { redelivered: true },
    });
    await expect(
      f.run({ kind: "computer.ack-workspace-edit", operationId }),
    ).resolves.toMatchObject({ ok: true });
    expect(f.shapes).toEqual([]);
  });

  it("leaves a lost edit answer without an offer", async () => {
    const f = fixture({ observe: { status: "unknown" } });
    const result = await f.run({
      kind: "computer.observe-workspace-edit",
      operationId,
    });
    expect(result).not.toHaveProperty("offered");
  });

  it("keeps the offer when a stored refusal needs a fallback message", async () => {
    const f = fixture({
      observe: {
        status: "done",
        code: "NEW_EDIT_FAILURE",
        answer: { status: "done", offered: operationId },
      },
    });
    const result = await f.run({
      kind: "computer.observe-workspace-edit",
      operationId,
    });
    expect(ProductConfigurationResultSchema.parse(result)).toMatchObject({
      ok: false,
      offered: operationId,
    });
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
