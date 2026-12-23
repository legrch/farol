// The folder commands as the desktop runs them today, recorded as golden rows
// that Go replays (`tests/integration/folder`): every command must answer the
// same code and evidence, ask the same owners in the same order and leave the
// same settings bytes. The real configuration commands, workspace ports,
// settings service (with Go's rules) and settings store run over a temporary
// folder. The disk under the approved folders, the Go inspection, browse and
// edit owners and the native pickers are scripted: no account, window or
// approved folder is involved.
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";

const disk = vi.hoisted(() => ({
  // What stands at a scripted path; every other path is the real disk.
  folders: new Map<
    string,
    { device: string; inode: string; kind: string; real: string } | null
  >(),
  note: (_event: string) => {},
  ids: [] as string[],
  next: 0,
}));

vi.mock("node:fs/promises", async (original) => {
  const real = await original<typeof import("node:fs/promises")>();
  const scripted = (file: unknown) =>
    typeof file === "string" && file.startsWith("/farol-folders/");
  const missing = () =>
    Object.assign(new Error("ENOENT"), { code: "ENOENT" as const });
  const lstat = async (file: string, options?: unknown) => {
    if (!scripted(file)) return real.lstat(file, options as undefined);
    disk.note(`measure:${file}`);
    const found = disk.folders.get(file);
    if (!found) throw missing();
    return {
      isDirectory: () => found.kind === "directory",
      isSymbolicLink: () => found.kind === "link",
      dev: BigInt(found.device),
      ino: BigInt(found.inode),
    };
  };
  const realpath = async (file: string) => {
    if (!scripted(file)) return real.realpath(file);
    disk.note(`realpath:${file}`);
    const found = disk.folders.get(file);
    if (!found) throw missing();
    return found.real;
  };
  return {
    ...real,
    lstat,
    realpath,
    default: { ...real, lstat, realpath },
  };
});

// The identifiers a command makes for itself are counted, so that a row is the
// same on every run.
const issued = vi.hoisted(() => ({ count: 0 }));
vi.mock("node:crypto", async (original) => {
  const real = await original<typeof import("node:crypto")>();
  // Only the desktop's own ids are recorded: the core the settings are read
  // from, and the bridge to it, name their requests with real ones.
  const randomUUID = () =>
    /[\\/](apps[\\/]desktop[\\/]bridge|tests[\\/]support)[\\/]/.test(
      new Error().stack!.split("\n")[2]!,
    )
      ? real.randomUUID()
      : `00000000-0000-4000-9000-${String(++issued.count).padStart(12, "0")}`;
  return { ...real, randomUUID, default: { ...real, randomUUID } };
});

import { BridgeError } from "../../apps/desktop/bridge/client";
import { createConfigurationComputer } from "../../apps/desktop/configuration/computer";
import { createWorkspaceCommands } from "../../apps/desktop/configuration/files";
import { ProductSettingsStore } from "../../apps/desktop/configuration/product";
import { workspaceCheckEvidence } from "../../apps/desktop/configuration/input";
import { createWorkspaceHost } from "../../apps/desktop/configuration/workspace";
import { DesktopAdmission } from "../../apps/desktop/host/admission";
import { AuthorityTransitionReservation } from "../../apps/desktop/host/transition";
import type { PendingWorkspaceEdit } from "../../src/apps/desktop/workspace-edit";
import { ProductConfigurationResultSchema } from "../../src/pkg/product-settings/contract";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../fixtures/guided-onboarding";
import { expectGoldenTable } from "../support/golden";
import { SettingsFaults } from "../support/recorders";
import { RuledConfigurationService } from "../support/rules";

const NOW = Date.parse("2026-10-04T09:00:00.000Z");
const HOME = "/farol-folders/home";
const A = "/farol-folders/a";
const B = "/farol-folders/b";
const C = "/farol-folders/c";
const NEW = "/farol-folders/new";
const ID_A = "00000000-0000-4000-8000-000000000001";
const ID_B = "00000000-0000-4000-8000-00000000000b";
const ID_C = "00000000-0000-4000-8000-00000000000c";
const ID_NONE = "00000000-0000-4000-8000-0000000000ff";
const CHECK = "00000000-0000-4000-8000-0000000000cc";
const EDIT = "00000000-0000-4000-8000-0000000000ee";
const SHA = "f".repeat(64);
const AFTER = "9".repeat(64);

const uuid = (n: number) =>
  `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
const sha = (bytes: string | Buffer) =>
  createHash("sha256").update(bytes).digest("hex").slice(0, 16);

// ---- starting documents ----

function document(change: (settings: any) => void = () => {}): string {
  const settings = guidedSettingsFixture() as any;
  const [first] = settings.computer.workspaces;
  first.root = A;
  settings.computer.commands = "workspace";
  settings.computer.workspaces = [
    first,
    {
      workspaceId: ID_B,
      root: B,
      label: "Unbound",
      access: "read",
      excludedPaths: [],
    },
    {
      workspaceId: ID_C,
      root: C,
      label: "Bound",
      access: "read",
      excludedPaths: [],
      rootIdentity: { device: "1", inode: "30" },
      accessCheck: {
        buildId: fixtureBuildId,
        computerGeneration: 1,
        verifiedAt: "2026-01-01T00:00:00.000Z",
        rootIdentity: { device: "1", inode: "30" },
      },
    },
  ];
  change(settings);
  return `${JSON.stringify(settings, null, 2)}\n`;
}

const goPending = {
  operationId: EDIT,
  workspaceId: ID_A,
  relativePath: "notes/a.txt",
  computerGeneration: 1,
  submittedAt: "2026-10-04T08:59:00.000Z",
  backend: "go-owner-v2",
  profileId: "00000000-0000-4000-8000-0000000000dd",
  beforeSha256: SHA,
};

const writable = (s: any) => {
  s.computer.workspaces[0].access = "write";
  s.setup.computer.verified.profile = "computer.local.write/1";
  s.setup.computer.verified.protocol = "mutable-workspace/1";
};

const documents = {
  ready: document(),
  write: document(writable),
  twin: document((s) => {
    writable(s);
    s.computer.workspaces[2].access = "write";
  }),
  pending: document((s) => {
    writable(s);
    s.computer.pendingEdit = goPending;
  }),
  legacy: document((s) => {
    writable(s);
    const { backend, profileId, beforeSha256, ...historical } = goPending;
    (void backend, profileId, beforeSha256);
    s.computer.pendingEdit = historical;
  }),
  uncertain: document((s) => {
    s.connectors.secureMcp.runtime.state = "outcome_unknown";
    s.connectors.secureMcp.attachment = null;
    s.setup.connect = {
      ...s.setup.connect,
      verified: null,
      outcomeUnknown: true,
    };
  }),
  git: document((s) => {
    s.computer.workspaces[0].gitMetadata = {
      gitDirectory: "/farol-folders/git/worktrees/a",
      commonDirectory: "/farol-folders/git",
    };
  }),
  broken: "{",
} as const;

// ---- what a row scripts ----

type Folder = {
  device: string;
  inode: string;
  kind: string;
  real: string;
} | null;
type Facts = Partial<{
  agent: boolean;
  connecting: boolean;
  running: boolean;
  closed: boolean;
  editing: boolean;
}>;
type Fault = Readonly<{ on: string; kind: "save" | "readback" }>;
/** What the Go owners answer, and what happens while they are asked. */
type Core = Partial<{
  inspect: Record<string, unknown>;
  list: Record<string, unknown>;
  search: Record<string, unknown>;
  snapshot: Record<string, unknown>;
  edit: Record<string, unknown>;
  observe: Record<string, unknown>;
  ack: Record<string, unknown>;
  profile: string;
}>;
type During = Partial<{
  disk: Record<string, Folder>;
  facts: Facts;
  write: boolean;
}>;
type Options = Readonly<{
  facts?: Facts;
  faults?: readonly Fault[];
  core?: Core;
  disk?: Record<string, Folder>;
  during?: During;
  /** Milliseconds that pass before the command. */
  later?: number;
  /** What the desktop's historical mutation journal holds from now on. */
  journal?: readonly Entry[];
}>;
/**
 * One thing below the journal root ("" is the root): a file with a text, a
 * link, a second name of a file, or else a directory.
 */
type Entry = Readonly<{
  at: string;
  mode?: number;
  text?: string;
  /** The text padded with spaces to this many bytes. */
  size?: number;
  link?: string;
  hard?: string;
}>;
type Step = Record<string, unknown>;
type Case = { name: string; document: string; steps: Step[] };

const folder = (inode: string, root: string, device = "1"): Folder => ({
  device,
  inode,
  kind: "directory",
  real: root,
});

const start = (): Record<string, Folder> => ({
  [A]: folder("2", A),
  [B]: folder("20", B),
  [C]: folder("30", C),
});

const inspected = (root: string, inode: string, extra: object = {}) => ({
  root: { path: root, device: "1", inode },
  ...extra,
});

const roots: string[] = [];
let now = NOW;
beforeAll(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
});
afterAll(async () => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

// Frozen: the rows of these two `add` steps hold no id. The removed writer drew
// one only after its own checks of the input and of the document; both are Go's
// now, so the service draws the id with the request Go then refuses. The Go
// replay reads the rows as they are.
const FROZEN: readonly string[] = [
  "a label over the limit",
  "unreadable settings",
];

const recorded: Record<string, string> = {
  addWorkspace: "add",
  recordFolderAccessCheck: "check",
  bindWorkspaceRootIdentity: "bind",
  recordComputerVerification: "verify",
  withdrawDriftedWorkspaceChecks: "withdraw",
  clearPendingWorkspaceEdit: "clear",
  releaseWorkspaceEditLease: "release",
  recordComputerMutationOutcomeUnknown: "uncertain",
};

/** One desktop process over one state folder. */
class Desktop {
  readonly steps: Step[] = [];
  private events: string[] = [];
  private facts: Facts = {};
  private faults: readonly Fault[] = [];
  private core: Core = {};
  private during: During | undefined;
  private written!: SettingsFaults;
  private picking = false;
  private dialog: { canceled: boolean; filePaths: string[] } | undefined;
  private pick: any = null;
  private edit: PendingWorkspaceEdit | null = null;
  private service!: RuledConfigurationService;
  private computer!: ReturnType<typeof createConfigurationComputer>;
  private host!: ReturnType<typeof createWorkspaceHost>;
  private made: string[] = [];
  private issued = 0;

  private constructor(
    private readonly root: string,
    private readonly name: string,
  ) {}

  static async open(
    name: keyof typeof documents,
    script = "",
  ): Promise<Desktop> {
    issued.count = 0;
    const root = await fs.realpath(
      await fs.mkdtemp(path.join(os.tmpdir(), "farol-folders-")),
    );
    roots.push(root);
    await fs.mkdir(path.join(root, "state"), { mode: 0o700 });
    await fs.writeFile(
      path.join(root, "state", "config.json"),
      documents[name],
      { mode: 0o600 },
    );
    disk.folders.clear();
    for (const [file, value] of Object.entries(start()))
      disk.folders.set(file, value);
    now = NOW;
    vi.setSystemTime(new Date(now));
    const desktop = new Desktop(root, script);
    await desktop.start();
    return desktop;
  }

  /** Ends the core of this state folder. */
  async end(): Promise<void> {
    await this.service.stopCore();
  }

  private async start(): Promise<void> {
    disk.note = (event) => {
      if (!this.picking) this.events.push(event);
    };
    const state = path.join(this.root, "state");
    const store = new ProductSettingsStore({ root: state });
    this.written = new SettingsFaults(path.join(state, "config.json"));
    this.service = new RuledConfigurationService(store, {
      now: () => new Date(now).toISOString(),
      homeDirectory: HOME,
      id: () => {
        const id = uuid(++this.issued + 100);
        this.made.push(id);
        return id;
      },
    });
    this.service.around = this.written.around;
    for (const [method, event] of Object.entries(recorded)) {
      const target = this.service as unknown as Record<
        string,
        (...args: unknown[]) => unknown
      >;
      const original = target[method]!.bind(this.service);
      target[method] = (...args: unknown[]) => {
        this.events.push(event);
        for (const fault of this.faults)
          if (fault.on === event) {
            if (fault.kind === "save") this.written.save = true;
            else this.written.readback = true;
          }
        const answer = original(...args);
        if (event !== "clear") return answer;
        // Go's clear gives up the hold itself; the rows hold that it was.
        return (answer as Promise<{ ok: boolean }>).then(async (result) => {
          if (result.ok)
            await this.service.releaseWorkspaceEditLease(args[0] as string);
          return result;
        });
      };
    }
    await this.service.initialize().catch(() => undefined);
    this.compose();
  }

  private meanwhile(): void {
    const during = this.during;
    this.during = undefined;
    for (const [file, value] of Object.entries(during?.disk ?? {}))
      disk.folders.set(file, value);
    if (during?.facts) Object.assign(this.facts, during.facts);
  }

  /** Another writer of this process takes its own turn in between. */
  private async write(): Promise<void> {
    const held = this.events.length;
    const result = await this.service.updateGeneral({
      openAtLaunch: "home",
      sidebarDefault: "full",
      activityDetail: "technical",
    });
    if (!result.ok) throw new Error(result.error);
    this.events.length = held;
  }

  private answer(value: Record<string, unknown> | undefined): any {
    if (!value) throw new Error("SYNTHETIC_UNSCRIPTED");
    if (typeof value.refused === "string")
      throw new BridgeError("refused", value.refused);
    if (typeof value.unknown === "string")
      throw new BridgeError("unknown", value.unknown);
    return structuredClone(value);
  }

  private compose(): void {
    const ask = async (event: string, value: keyof Core) => {
      this.events.push(event);
      if (this.during?.write) await this.write();
      this.meanwhile();
      return this.answer(this.core[value] as Record<string, unknown>);
    };
    const core = {
      operationsLink: undefined,
      inspectSettingsWorkspace: (g: number, id: string) =>
        ask(`inspect:${g}:${id}`, "inspect"),
      listSettingsWorkspace: (g: number, id: string, at: string) =>
        ask(`list:${g}:${id}:${at}`, "list"),
      searchSettingsWorkspace: (
        g: number,
        id: string,
        at: string,
        pattern: string,
      ) => ask(`search:${g}:${id}:${at}:${pattern}`, "search"),
      snapshotSettingsWorkspace: (g: number, id: string, at: string) =>
        ask(`snapshot:${g}:${id}:${at}`, "snapshot"),
      settingsMutationProfile: () => {
        this.events.push("profile");
        if (this.core.profile === "unavailable")
          throw new BridgeError("unavailable", "host_mutation_unavailable");
        return this.core.profile ?? "profile";
      },
      editSettingsWorkspace: (...args: unknown[]) =>
        ask(`edit:${args.join("|")}`, "edit"),
      observeSettingsMutation: (pending: { operationId: string }) =>
        ask(`observe:${pending.operationId}`, "observe"),
      acknowledgeSettingsMutation: (operationId: string) =>
        ask(`ack:${operationId}`, "ack"),
    };
    const self = this;
    const failure = (error: string) =>
      ProductConfigurationResultSchema.parse({
        ok: false,
        error,
        snapshot: self.service.snapshot(),
      });
    const desktopAdmission = {
      occupied: (name: string) =>
        name === "connector-task"
          ? self.facts.connecting === true
          : self.facts.editing === true,
      closed: () => self.facts.closed === true,
      reserveAdmitted: () => ({ release: () => {} }),
    };
    const connector = () => ({
      isRunning: () => {
        self.events.push("running");
        return self.facts.running === true;
      },
    });
    const commands = createWorkspaceCommands({
      configuration: () => self.service,
      configurationFailure: failure as never,
      desktopGoCore: () => core as never,
      compiledGoCore: () => "go",
      nativeWorkspace: {} as never,
      window: () => ({}) as never,
      showOpenDialog: async () => self.dialog!,
      env: {},
    });
    this.host = createWorkspaceHost({
      configuration: () => self.service,
      authorityTransitions: new AuthorityTransitionReservation(),
      desktopAdmission: desktopAdmission as unknown as DesktopAdmission,
      codexAgentOperationActive: () => self.facts.agent === true,
      secureMcpConnectorRuntime: connector,
      workspaceCheckEvidence,
      window: () => ({}) as never,
      showOpenDialog: async () => self.dialog!,
      showMessageBox: async () => ({ response: 0 }),
      discoverExecutables: async () => ({}) as never,
      env: {},
    });
    this.computer = createConfigurationComputer({
      configuration: () => self.service,
      codexAgentOperationActive: () => self.facts.agent === true,
      configurationFailure: failure as never,
      getPendingWorkspacePick: () => self.pick,
      setPendingWorkspacePick: (value) => {
        self.pick = value;
      },
      selectedWorkspace: async () => {
        self.picking = true;
        try {
          return await self.host.selectedWorkspace();
        } finally {
          self.picking = false;
          self.meanwhile();
        }
      },
      measuredRootIdentity: this.host.measuredRootIdentity,
      inspectOwnerWorkspace: commands.inspectOwnerWorkspace,
      buildIdentity: () => ({ buildId: fixtureBuildId }),
      workspaceReadFailure: commands.workspaceReadFailure,
      desktopAdmission: desktopAdmission as never,
      secureMcpConnectorRuntime: connector as never,
      runtime: () => ({ identity: "runtime-fixture" }),
      verifiedProductWorkspace: commands.verifiedProductWorkspace,
      listOwnerWorkspace: commands.listOwnerWorkspace,
      desktopGoCore: () => core as never,
      compiledGoCore: () => "go",
      verificationWorkspaceAction: () => null,
      getPendingWorkspaceEdit: () => self.edit,
      setPendingWorkspaceEdit: (value) => {
        self.edit = value;
      },
      selectedWorkspaceFile: async (workspace, labels) => {
        self.events.push("picker");
        const chosen = await commands.selectedWorkspaceFile(workspace, labels);
        // A scripted write belongs to the read, not to the open picker.
        if (!self.during?.write) self.meanwhile();
        return chosen;
      },
      goWorkspaceEditResult: commands.goWorkspaceEditResult,
      statePaths: () => ({
        workspaceMutations: path.join(self.root, "mutations"),
      }),
      workspaceMutationFailure: commands.workspaceMutationFailure,
      workspaceCommandFailure: commands.workspaceCommandFailure,
    });
  }

  private prepare(options: Options): void {
    this.events = [];
    this.made = [];
    this.facts = { ...options.facts };
    this.faults = options.faults ?? [];
    this.core = options.core ?? {};
    this.during = options.during ? structuredClone(options.during) : undefined;
    this.written.clear();
    for (const [file, value] of Object.entries(options.disk ?? {}))
      disk.folders.set(file, value);
    now += options.later ?? 0;
    vi.setSystemTime(new Date(now));
  }

  private async plant(entries: readonly Entry[]): Promise<void> {
    const root = path.join(this.root, "mutations");
    for (const entry of entries) {
      const at = path.join(root, entry.at);
      if (entry.link !== undefined) await fs.symlink(entry.link, at);
      else if (entry.hard !== undefined)
        await fs.link(path.join(root, entry.hard), at);
      else {
        if (entry.text !== undefined)
          await fs.writeFile(at, entry.text.padEnd(entry.size ?? 0));
        else await fs.mkdir(at);
        await fs.chmod(
          at,
          entry.mode ?? (entry.text === undefined ? 0o700 : 0o600),
        );
      }
    }
  }

  private async observe(
    op: string,
    a: object,
    options: Options,
    r: string,
    ev: unknown,
  ): Promise<void> {
    this.written.clear();
    if (op === "add" && FROZEN.includes(this.name)) {
      expect(this.made).toHaveLength(1);
      this.made = [];
    }
    this.steps.push({
      op,
      a,
      ...(options.facts ? { f: options.facts } : {}),
      ...(options.faults ? { faults: options.faults } : {}),
      ...(options.core ? { core: options.core } : {}),
      ...(options.disk ? { disk: options.disk } : {}),
      ...(options.during ? { during: options.during } : {}),
      ...(options.later ? { later: options.later } : {}),
      ...(options.journal ? { journal: options.journal } : {}),
      ...(this.made.length ? { ids: this.made } : {}),
      r,
      ...(ev === undefined ? {} : { ev }),
      e: this.events,
      d: await fs
        .readFile(path.join(this.root, "state", "config.json"))
        .then(sha, () => ""),
    });
  }

  private async run(
    op: string,
    command: any,
    a: object,
    options: Options,
  ): Promise<any> {
    this.prepare(options);
    if (options.journal) await this.plant(options.journal);
    let result: any;
    try {
      result = await this.computer.configureAdmittedComputer(command);
    } catch {
      result = { ok: false, error: "THROWN" };
    }
    const evidence = result.ok ? result.evidence : undefined;
    // A random identifier is what the command made, not what it chose.
    if (evidence?.kind === "computer.workspace-pick")
      this.made.push(evidence.selectionId);
    if (
      evidence?.kind === "computer.workspace-edit-preview" &&
      this.events.some((event) => event.startsWith("snapshot:"))
    )
      this.made.push(evidence.operationId);
    await this.observe(
      op,
      a,
      options,
      result.ok ? "ok" : result.error,
      evidence,
    );
    return evidence;
  }

  private dialogFor(picked: string | null): void {
    this.dialog =
      picked === null
        ? { canceled: true, filePaths: [] }
        : { canceled: false, filePaths: [picked] };
  }

  /** What the desktop measured at the pick, which Go is given. */
  private measured(picked: string | null): object {
    if (picked === null) return { state: "cancelled" };
    const found = disk.folders.get(picked);
    if (!found || found.kind !== "directory") return { state: "invalid" };
    return {
      state: "chosen",
      root: found.real,
      label: path.basename(found.real),
      identity: { device: found.device, inode: found.inode },
    };
  }

  async choose(picked: string | null, options: Options = {}): Promise<string> {
    for (const [file, value] of Object.entries(options.disk ?? {}))
      disk.folders.set(file, value);
    this.dialogFor(picked);
    const evidence = await this.run(
      "choose",
      { kind: "computer.choose-workspace" },
      { picked: this.measured(picked) },
      options,
    );
    return evidence?.selectionId ?? uuid(999);
  }

  async add(
    how: Readonly<{ selection?: string; picked?: string | null }>,
    options: Options = {},
    access?: "read" | "write",
  ): Promise<void> {
    for (const [file, value] of Object.entries(options.disk ?? {}))
      disk.folders.set(file, value);
    if (how.selection === undefined) this.dialogFor(how.picked ?? null);
    await this.run(
      "add",
      {
        kind: "computer.add-workspace",
        ...(how.selection ? { selectionId: how.selection } : {}),
        ...(access ? { access } : {}),
      },
      {
        ...(how.selection
          ? { selectionId: how.selection }
          : { picked: this.measured(how.picked ?? null) }),
        ...(access ? { access } : {}),
      },
      options,
    );
  }

  check(workspaceId: string, options: Options = {}, checkId?: string) {
    const command = {
      kind: "computer.check-folder",
      workspaceId,
      ...(checkId ? { checkId } : {}),
    };
    return this.run("check", command, command, options);
  }

  verify(workspaceId: string, options: Options = {}, extra: object = {}) {
    const command = {
      kind: "computer.verify-workspace",
      workspaceId,
      ...extra,
    };
    return this.run("verify", command, command, options);
  }

  list(workspaceId: string, options: Options = {}) {
    const command = {
      kind: "computer.list-workspace",
      workspaceId,
      relativePath: ".",
    };
    return this.run("list", command, command, options);
  }

  search(workspaceId: string, options: Options = {}) {
    const command = {
      kind: "computer.search-workspace",
      workspaceId,
      relativePath: ".",
      pattern: "needle",
    };
    return this.run("search", command, command, options);
  }

  async preview(
    workspaceId: string,
    file: string | null,
    options: Options = {},
  ): Promise<string> {
    this.dialogFor(file);
    const evidence = await this.run(
      "prepare",
      { kind: "computer.prepare-workspace-edit", workspaceId },
      { workspaceId, file },
      options,
    );
    return evidence?.operationId ?? uuid(998);
  }

  apply(operationId: string, options: Options = {}) {
    const command = {
      kind: "computer.apply-workspace-edit",
      operationId,
      oldText: "old",
      newText: "new",
    };
    return this.run("apply", command, command, options);
  }

  one(
    op: "cancel" | "observe" | "ack",
    operationId: string,
    options: Options = {},
  ) {
    const kind = `computer.${op}-workspace-edit`;
    return this.run(op, { kind, operationId }, { operationId }, options);
  }

  async launch(options: Options = {}): Promise<void> {
    this.prepare(options);
    const warned = vi.spyOn(console, "warn").mockImplementation(() => {});
    let settled: boolean;
    const drifts: string[] = [];
    let report: unknown;
    try {
      settled = await this.host.withdrawDriftedWorkspaceChecksAtLaunch();
    } finally {
      for (const [line] of warned.mock.calls) {
        const [name, ...rest] = String(line).split(":");
        const value = JSON.parse(rest.join(":")) as { drift?: string };
        if (name === "FAROL_WORKSPACE_ROOT_OBSERVED") drifts.push(value.drift!);
        else report = value;
      }
      warned.mockRestore();
    }
    await this.observe("launch", {}, options, settled ? "ok" : "held", {
      drifts,
      ...(report ? { report } : {}),
    });
  }
}

// ---- the cases ----

type Script = [
  string,
  keyof typeof documents,
  (desktop: Desktop) => Promise<unknown>,
];
const scripts: Script[] = [];
const script = (
  name: string,
  document: keyof typeof documents,
  run: (desktop: Desktop) => Promise<unknown>,
) => scripts.push([name, document, run]);

const fresh = { [NEW]: folder("40", NEW) };
const replaced = folder("77", NEW);
const save = (on: string): Fault => ({ on, kind: "save" });
const readback = (on: string): Fault => ({ on, kind: "readback" });
const HIDDEN = `${HOME}/.ssh`;
const LONG = `/farol-folders/${"n".repeat(130)}`;

// ---- pick and add ----

script("a folder is picked and added once", "ready", async (d) => {
  const id = await d.choose(NEW, { disk: fresh });
  await d.add({ selection: id });
  await d.add({ selection: id });
});
script("a pick for writing", "ready", async (d) => {
  await d.add({ selection: await d.choose(NEW, { disk: fresh }) }, {}, "write");
});
script("an approved folder is picked again", "ready", async (d) => {
  await d.add({ selection: await d.choose(A) });
});
script("the picker", "ready", async (d) => {
  await d.choose(null);
  await d.choose("/farol-folders/absent");
  await d.add({ picked: null });
  await d.add({ picked: "/farol-folders/absent" });
  await d.add({ picked: NEW }, { disk: fresh });
});
script("an Agent refuses the picker and the add", "ready", async (d) => {
  const id = await d.choose(NEW, { disk: fresh });
  await d.choose(NEW, { facts: { agent: true } });
  await d.add({ selection: id }, { facts: { agent: true } });
  await d.add({ selection: id });
});
script("an Agent starts while the picker is open", "ready", async (d) => {
  const id = await d.choose(NEW, {
    disk: fresh,
    during: { facts: { agent: true } },
  });
  await d.add({ selection: id });
});
script("a new pick replaces the one before it", "ready", async (d) => {
  const first = await d.choose(NEW, { disk: fresh });
  await d.choose(null);
  await d.add({ selection: first });
});
script("a pick lasts five minutes", "ready", async (d) => {
  const id = await d.choose(NEW, { disk: fresh });
  await d.add({ selection: id }, { later: 300_000 });
  await d.add({ selection: await d.choose(NEW) }, { later: 299_999 });
});
script("another selection consumes the pick", "ready", async (d) => {
  const id = await d.choose(NEW, { disk: fresh });
  await d.add({ selection: uuid(5) });
  await d.add({ selection: id });
});
script("the picked folder is replaced", "ready", async (d) => {
  const id = await d.choose(NEW, { disk: fresh });
  await d.add({ selection: id }, { disk: { [NEW]: replaced } });
  await d.add({ selection: await d.choose(NEW) }, { disk: { [NEW]: null } });
});
script("an approved folder was replaced at the pick", "ready", async (d) => {
  const id = await d.choose(A);
  await d.add({ selection: id }, { disk: { [A]: folder("5", A) } });
});
script("a protected store", "ready", async (d) => {
  await d.add({
    selection: await d.choose(HIDDEN, {
      disk: { [HIDDEN]: folder("50", HIDDEN) },
    }),
  });
});
script("a label over the limit", "ready", async (d) => {
  await d.add({
    selection: await d.choose(LONG, { disk: { [LONG]: folder("51", LONG) } }),
  });
});
script("an add that is not written", "ready", async (d) => {
  const id = await d.choose(NEW, { disk: fresh });
  await d.add({ selection: id }, { faults: [save("add")] });
});
script("an add that is not read back", "ready", async (d) => {
  const id = await d.choose(NEW, { disk: fresh });
  await d.add({ selection: id }, { faults: [readback("add")] });
});

// ---- check folder ----

const okA = { inspect: inspected(A, "2") };
script("a folder is checked", "ready", async (d) => {
  await d.check(ID_A, { core: okA }, CHECK);
  await d.check(ID_A, {
    core: { inspect: inspected(A, "2", { writableByOthers: true }) },
  });
});
script("what cannot be checked", "ready", async (d) => {
  await d.check(ID_NONE);
  await d.check(ID_B);
});
script("a checked folder that is gone", "ready", (d) =>
  d.check(ID_A, { disk: { [A]: null } }),
);
script("a checked folder on a renumbered device", "ready", (d) =>
  d.check(ID_A, {
    disk: { [A]: folder("2", A, "9") },
    core: {
      inspect: { root: { path: A, device: "9", inode: "2" } },
    },
  }),
);
for (const code of [
  "WORKSPACE_PATH_REFUSED",
  "WORKSPACE_ROOT_CHANGED",
  "COMPUTER_APPROVAL_NOT_FOUND",
  "WORKSPACE_HELPER_FAILED",
  "something_else",
])
  script(`a check refused with ${code}`, "ready", (d) =>
    d.check(ID_A, { core: { inspect: { refused: code } } }),
  );
script("a check whose inspection is unknown", "ready", (d) =>
  d.check(ID_A, { core: { inspect: { unknown: "connection_lost" } } }),
);
script("an inspection of another root", "ready", async (d) => {
  await d.check(ID_A, { core: { inspect: inspected(B, "2") } });
  await d.check(ID_A, { core: { inspect: inspected(A, "3") } });
});
script("the folder changes while it is checked", "ready", (d) =>
  d.check(ID_A, { core: okA, during: { disk: { [A]: folder("3", A) } } }),
);
script("settings move while a folder is checked", "ready", (d) =>
  d.check(ID_A, { core: okA, during: { write: true } }),
);
script("a check that is not written", "ready", (d) =>
  d.check(ID_A, { core: okA, faults: [save("check")] }),
);
script("a refused check that is not written", "ready", (d) =>
  d.check(ID_A, { disk: { [A]: null }, faults: [save("check")] }),
);

// ---- verify ----

const okB = { inspect: inspected(B, "20") };
const okC = { inspect: inspected(C, "30") };
const layout = {
  gitDirectory: "/farol-folders/git/worktrees/a",
  commonDirectory: "/farol-folders/git",
};
const gitA = { inspect: inspected(A, "2", { gitMetadata: layout }) };
const identityA = { confirms: { rootIdentity: { device: "1", inode: "2" } } };

script("a folder is verified", "ready", async (d) => {
  await d.verify(ID_A, { core: okA }, { checkId: CHECK });
  await d.verify(ID_A, {
    core: { inspect: inspected(A, "2", { writableByOthers: true }) },
  });
  await d.verify(ID_C, { core: okC });
});
script("an unbound folder is bound and verified", "ready", async (d) => {
  await d.verify(ID_B, { core: okB });
});
script("an unbound folder under a revision", "ready", (d) =>
  d.verify(ID_B, { core: okB }, { expectedRevision: 1 }),
);
script("a verification under its revision", "ready", async (d) => {
  await d.verify(ID_A, { core: okA }, { expectedRevision: 9 });
  await d.verify(ID_A, { core: okA }, { expectedRevision: 1 });
});
script("settings move while a folder is verified", "ready", async (d) => {
  await d.verify(
    ID_A,
    { core: okA, during: { write: true } },
    { expectedRevision: 1 },
  );
});
script("nothing to verify", "ready", (d) => d.verify(ID_NONE));
script("unreadable settings", "broken", async (d) => {
  await d.check(ID_A);
  await d.verify(ID_A);
  await d.list(ID_A);
  await d.search(ID_A);
  await d.preview(ID_A, `${A}/x`);
  await d.one("observe", EDIT);
  await d.one("ack", EDIT);
  await d.add({ picked: A });
  await d.launch();
});
script("an unattended check confirms", "ready", async (d) => {
  await d.verify(ID_A, { core: okA }, identityA);
});
for (const measured of [folder("3", A), folder("2", A, "9"), null])
  script(
    `an unattended check over ${measured ? `${measured.device}:${measured.inode}` : "nothing"}`,
    "ready",
    (d) => d.verify(ID_A, { disk: { [A]: measured } }, identityA),
  );
script("a confirmed Git layout", "git", (d) =>
  d.verify(ID_A, { core: gitA }, identityA),
);
script("a changed Git layout is not confirmed", "git", async (d) => {
  await d.verify(ID_A, { core: okA }, identityA);
  await d.verify(
    ID_A,
    {
      core: {
        inspect: inspected(A, "2", {
          gitMetadata: { ...layout, gitDirectory: "/farol-folders/git/x" },
        }),
      },
    },
    identityA,
  );
  await d.verify(ID_A, { core: okA });
});
script("a folder that is gone is withdrawn", "ready", async (d) => {
  await d.verify(ID_A, { disk: { [A]: null } });
  await d.verify(ID_A);
});
script("a path that is no folder any more", "ready", (d) =>
  d.verify(ID_A, {
    disk: { [A]: { device: "1", inode: "2", kind: "link", real: B } },
  }),
);
script("an unbound folder that is gone", "ready", (d) =>
  d.verify(ID_B, { disk: { [B]: null } }),
);
for (const facts of [
  { agent: true },
  { connecting: true },
  { running: true },
  { closed: true },
] as const)
  script(`a gone folder while ${Object.keys(facts)[0]}`, "ready", (d) =>
    d.verify(ID_A, { disk: { [A]: null }, facts }),
  );
script("a withdrawal that is not written", "ready", (d) =>
  d.verify(ID_A, { disk: { [A]: null }, faults: [save("withdraw")] }),
);
script("a withdrawal that is not read back", "ready", (d) =>
  d.verify(ID_A, { disk: { [A]: null }, faults: [readback("withdraw")] }),
);
script("a withdrawal beside an unknown connector", "uncertain", (d) =>
  d.verify(ID_A, { disk: { [A]: null } }),
);
script("an unbound folder while a connector runs", "ready", async (d) => {
  await d.verify(ID_B, { facts: { running: true } });
  await d.verify(ID_B, { facts: { connecting: true } });
  await d.verify(ID_B, { facts: { agent: true } });
});
script("a binding that is not written", "ready", (d) =>
  d.verify(ID_B, { faults: [save("bind")] }),
);
for (const code of [
  "WORKSPACE_ROOT_CHANGED",
  "WORKSPACE_NOT_FOUND",
  "WORKSPACE_PATH_REFUSED",
  "WORKSPACE_HELPER_FAILED",
  "WORKSPACE_REQUEST_CANCELLED",
  "AUTHORITY_EXPIRED",
])
  script(`a verification refused with ${code}`, "ready", (d) =>
    d.verify(ID_A, { core: { inspect: { refused: code } } }),
  );
script("a refused verification of another root", "ready", (d) =>
  d.verify(ID_A, { core: { inspect: inspected(B, "2") } }),
);
for (const changed of [folder("3", A), folder("2", A, "9"), null])
  script(
    `the folder is ${changed ? `${changed.device}:${changed.inode}` : "gone"} after the inspection`,
    "ready",
    (d) => d.verify(ID_A, { core: okA, during: { disk: { [A]: changed } } }),
  );
for (const facts of [
  { agent: true },
  { connecting: true },
  { running: true },
] as const)
  script(
    `${Object.keys(facts)[0]} starts during the inspection`,
    "ready",
    (d) => d.verify(ID_A, { core: okA, during: { facts } }),
  );
script("a running connector refuses the record", "ready", (d) =>
  d.verify(ID_A, { core: okA, facts: { running: true } }),
);
script("a verification that is not written", "ready", (d) =>
  d.verify(ID_A, { core: okA, faults: [save("verify")] }),
);
script("a verification that is not read back", "ready", (d) =>
  d.verify(ID_A, { core: okA, faults: [readback("verify")] }),
);

// ---- list and search ----

const listed = {
  list: { ...inspected(A, "2"), entries: ["a.txt", "b"], truncated: false },
};
const found = {
  search: {
    ...inspected(A, "2"),
    matches: [{ path: "a.txt", line: "3", text: "needle", truncated: false }],
    resultLimited: false,
    scanLimited: true,
  },
};
script("an approved folder is read", "ready", async (d) => {
  await d.list(ID_A, { core: listed });
  await d.search(ID_A, { core: found });
});
script("what cannot be read", "ready", async (d) => {
  await d.list(ID_NONE);
  await d.list(ID_C);
  await d.search(ID_NONE);
  await d.search(ID_C);
});
script("reads of a renumbered folder", "ready", async (d) => {
  const root = { path: A, device: "9", inode: "2" };
  await d.list(ID_A, { core: { list: { ...listed.list, root } } });
  await d.search(ID_A, { core: { search: { ...found.search, root } } });
});
script("reads of another root", "ready", async (d) => {
  const root = { path: B, device: "1", inode: "2" };
  await d.list(ID_A, { core: { list: { ...listed.list, root } } });
  await d.search(ID_A, { core: { search: { ...found.search, root } } });
});
script("settings move during a read", "ready", async (d) => {
  await d.list(ID_A, { core: listed, during: { write: true } });
});
for (const answer of [
  { refused: "WORKSPACE_PATH_REFUSED" },
  { refused: "WORKSPACE_SEARCH_TIMEOUT" },
  { refused: "WORKSPACE_NOT_TEXT" },
  { refused: "AUTHORITY_PATH_DENIED" },
  { unknown: "connection_lost" },
  { unknown: "WORKSPACE_NOT_TEXT" },
])
  script(
    `a read that is ${Object.keys(answer)[0]} ${Object.values(answer)[0]}`,
    "ready",
    async (d) => {
      await d.list(ID_A, { core: { list: answer } });
      await d.search(ID_A, { core: { search: answer } });
    },
  );

// ---- the guarded edit ----

const snapshot = {
  snapshot: {
    ...inspected(A, "2"),
    workspaceId: ID_A,
    relativePath: "notes/a.txt",
    bytes: 12,
    sha256: SHA,
  },
};
const FILE = `${A}/notes/a.txt`;
const completed = {
  state: "offered",
  retention: "durable",
  receiptId: "1",
  result: {
    operationId: EDIT,
    workspaceId: ID_A,
    computerGeneration: "1",
    phase: "completed",
    publication: "durable",
    receipt: {
      relativePath: "notes/a.txt",
      operation: "edit",
      bytes: "12",
      replacements: 1,
      beforeSHA256: SHA,
      afterSHA256: AFTER,
    },
  },
};
const failed = (phase: string, code: string) => ({
  state: "offered",
  retention: "memory_only",
  receiptId: "1",
  result: {
    operationId: EDIT,
    workspaceId: ID_A,
    computerGeneration: "1",
    phase,
    publication: "memory_only",
    failure: { code, source: "operation-store" },
  },
});

script("an edit is previewed and applied once", "write", async (d) => {
  const id = await d.preview(ID_A, FILE, { core: snapshot });
  await d.preview(ID_A, FILE);
  await d.apply(id, { core: { edit: completed } });
  await d.apply(id, { core: { edit: completed } });
});
script("what cannot be previewed", "write", async (d) => {
  await d.preview(ID_A, FILE, { facts: { editing: true } });
  await d.preview(ID_NONE, FILE);
  await d.preview(ID_C, FILE);
  await d.preview(ID_A, null);
  await d.preview(ID_A, `${B}/notes/a.txt`);
  await d.preview(ID_A, A);
});
script("a folder without write approval", "ready", (d) =>
  d.preview(ID_A, FILE),
);
script("an edit waits for its delivery", "pending", (d) =>
  d.preview(ID_A, FILE),
);
for (const answer of [
  { refused: "WORKSPACE_NOT_TEXT" },
  { refused: "AUTHORITY_PATH_DENIED" },
  { unknown: "connection_lost" },
  { ...snapshot.snapshot, root: { path: A, device: "9", inode: "2" } },
  { ...snapshot.snapshot, relativePath: "other" },
])
  script(
    `a snapshot answering ${JSON.stringify(answer).slice(0, 60)}`,
    "write",
    async (d) => {
      const id = await d.preview(ID_A, FILE, {
        core: { snapshot: answer },
      });
      await d.apply(id);
    },
  );
script("settings move while a file is read", "write", async (d) => {
  await d.preview(ID_A, FILE, { core: snapshot, during: { write: true } });
});
script("a preview lasts ten minutes", "write", async (d) => {
  const id = await d.preview(ID_A, FILE, { core: snapshot });
  await d.apply(id, { later: 600_000 });
  await d.apply(id);
  const second = await d.preview(ID_A, FILE, { core: snapshot });
  await d.apply(second, { later: 599_999, core: { edit: completed } });
});
script("an expired preview is replaced", "write", async (d) => {
  await d.preview(ID_A, FILE, { core: snapshot });
  await d.preview(ID_A, FILE, { core: snapshot, later: 600_000 });
});
script("a preview of another folder is kept", "twin", async (d) => {
  await d.preview(ID_A, FILE, { core: snapshot });
  await d.verify(ID_C, { core: okC });
  await d.preview(ID_C, `${C}/x`);
});
script("a preview is cancelled once", "write", async (d) => {
  const id = await d.preview(ID_A, FILE, { core: snapshot });
  await d.one("cancel", uuid(7));
  await d.one("cancel", id);
  await d.one("cancel", id);
  await d.apply(id);
});
script("an apply that names another preview", "write", async (d) => {
  const id = await d.preview(ID_A, FILE, { core: snapshot });
  await d.apply(uuid(7));
  await d.apply(id, { facts: { editing: true } });
  await d.apply(id, { core: { edit: completed } });
});
script("a preview of settings that moved on", "write", async (d) => {
  const id = await d.preview(ID_A, FILE, { core: snapshot });
  await d.check(ID_A, { core: okA, disk: { [A]: null } });
  await d.verify(ID_C, { core: okC });
  await d.apply(id);
});
script("no mutation owner", "write", async (d) => {
  const id = await d.preview(ID_A, FILE, { core: snapshot });
  await d.apply(id, { core: { profile: "unavailable" } });
  await d.apply(id);
});
for (const answer of [
  { state: "pending" },
  failed("failed", "WORKSPACE_EDIT_NOT_UNIQUE"),
  failed("failed", "COMPUTER_MUTATION_OPERATION_CONFLICT"),
  failed("failed", "AUTHORITY_PATH_DENIED"),
  failed("failed", "WORKSPACE_HELPER_FAILED"),
  failed("outcome_unknown", "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"),
  { refused: "settings_delivery_conflict" },
  { unknown: "connection_lost" },
])
  script(
    `an edit answering ${JSON.stringify(answer).slice(0, 40)} ${JSON.stringify((answer as any).result?.failure?.code ?? "")}`,
    "write",
    async (d) => {
      const id = await d.preview(ID_A, FILE, { core: snapshot });
      await d.apply(id, { core: { edit: answer } });
      await d.apply(id, { core: { edit: completed } });
    },
  );

// ---- the pending delivery ----

script("a pending edit is observed and acknowledged", "pending", async (d) => {
  await d.one("observe", uuid(7));
  await d.one("ack", uuid(7));
  await d.one("observe", EDIT, { facts: { editing: true } });
  await d.one("ack", EDIT, { facts: { editing: true } });
  await d.one("observe", EDIT, { core: { observe: completed } });
  await d.one("ack", EDIT, { core: { ack: {} } });
});
for (const answer of [
  { state: "pending" },
  failed("outcome_unknown", "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"),
  { refused: "settings_delivery_conflict" },
])
  script(
    `an observation answering ${JSON.stringify(answer).slice(0, 40)}`,
    "pending",
    async (d) => {
      await d.one("observe", EDIT, { core: { observe: answer } });
      await d.one("ack", EDIT, {
        core: { ack: { refused: "settings_delivery_offer_missing" } },
      });
    },
  );
script("an edit of the historical journal", "legacy", async (d) => {
  await d.one("ack", EDIT);
  await d.one("ack", EDIT);
});

// ---- the historical journal ----

// The record's name is the digest of who admitted the edit.
const identity = (operationId: string, generation: number) => [
  operationId,
  "owner-desktop",
  "desktop-computer-session",
  "desktop-computer-task",
  generation,
  "desktop-main",
];
const named = (operationId = EDIT, generation = 1) =>
  `mutations/${createHash("sha256")
    .update(JSON.stringify(identity(operationId, generation)))
    .digest("hex")}.json`;
const journaled = {
  receipt: {
    kind: "workspace.mutation",
    operation: "edit",
    relativePath: "notes/a.txt",
    bytes: 12,
    replacements: 1,
    beforeSha256: SHA,
    afterSha256: AFTER,
  },
};
const lost = {
  code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  source: "operation-store",
};
type Changed = Partial<{
  schemaVersion: number;
  kind: string;
  generation: number;
  workspaceId: string;
  phase: string;
  outcome: unknown;
  extra: unknown;
}>;
const written = (changed: Changed = {}) => {
  const [operationId, ownerId, sessionId, taskId, taskEpoch, participantId] =
    identity(EDIT, changed.generation ?? 1);
  return `${JSON.stringify({
    schemaVersion: changed.schemaVersion ?? 1,
    kind: changed.kind ?? "workspace_mutation",
    record: {
      identity: {
        operationId,
        ownerId,
        sessionId,
        taskId,
        taskEpoch,
        participantId,
      },
      workspaceId: changed.workspaceId ?? ID_A,
      requestDigest: SHA,
      phase: changed.phase ?? "completed",
      outcome: changed.outcome === undefined ? journaled : changed.outcome,
      ...(changed.extra === undefined ? {} : { extra: changed.extra }),
    },
  })}\n`;
};
const held: readonly Entry[] = [{ at: "" }, { at: "mutations" }];
const record = (changed: Changed = {}, entry: Partial<Entry> = {}) => [
  ...held,
  { at: named(), text: written(changed), ...entry },
];

const journals: [string, readonly Entry[] | undefined][] = [
  ["no journal", undefined],
  ["only its root", [{ at: "" }]],
  ["no record", held],
  ["a completed record", record()],
  [
    "a completed record of a new file",
    record({
      outcome: {
        receipt: {
          ...journaled.receipt,
          operation: "write",
          beforeSha256: null,
        },
      },
    }),
  ],
  ...(
    [
      ["WORKSPACE_MUTATION_CONFLICT", "native-workspace"],
      ["AUTHORITY_PATH_DENIED", "computer-policy"],
      ["WORKSPACE_HELPER_FAILED", "operation-store"],
    ] as const
  ).map(([code, source]): [string, readonly Entry[]] => [
    `a record failed with ${code}`,
    record({ phase: "failed", outcome: { code, source } }),
  ]),
  ["a prepared record", record({ phase: "prepared", outcome: null })],
  ["an unknown record", record({ phase: "outcome_unknown", outcome: lost })],
  ["a record of another folder", record({ workspaceId: ID_C })],
  ["a record of another generation", record({ generation: 2 })],
  [
    "only the record of another edit",
    [...held, { at: named(ID_NONE), text: written() }],
  ],
  ["a corrupt record", record({}, { text: "{" })],
  ["a record with an unknown field", record({ extra: true })],
  ["a record of another kind", record({ kind: "workspace_run" })],
  ["a record of another schema", record({ schemaVersion: 2 })],
  ["a completed record without a receipt", record({ outcome: null })],
  [
    "a failed record that is unknown",
    record({ phase: "failed", outcome: lost }),
  ],
  ["an empty record", record({}, { text: "" })],
  ["a record of the largest size", record({}, { size: 65_536 })],
  ["an oversized record", record({}, { size: 65_537 })],
  ["a record others can read", record({}, { mode: 0o640 })],
  [
    "a record with a second name",
    [...record(), { at: "mutations/other", hard: named() }],
  ],
  [
    "a record that is a link",
    [
      ...held,
      { at: "kept", text: written() },
      { at: named(), link: "../kept" },
    ],
  ],
  ["a record that is a directory", [...held, { at: named() }]],
  [
    "a record still being written",
    [...record(), { at: `mutations/.${named().slice(10)}.tmp-1`, text: "{" }],
  ],
  ["records others can list", [{ at: "" }, { at: "mutations", mode: 0o750 }]],
  ["a root others can list", [{ at: "", mode: 0o755 }, { at: "mutations" }]],
  [
    "records behind a link",
    [{ at: "" }, { at: "kept" }, { at: "mutations", link: "kept" }],
  ],
  [
    "a root that is a link",
    [{ at: "../kept" }, { at: "../kept/mutations" }, { at: "", link: "kept" }],
  ],
  ["a root that is a file", [{ at: "", text: "x" }]],
];
for (const [name, journal] of journals)
  script(`a historical journal with ${name}`, "legacy", async (d) => {
    await d.one("observe", EDIT, journal ? { journal } : {});
    await d.one("ack", EDIT);
  });

// ---- the launch ----

script("a launch over folders that stand", "ready", (d) => d.launch());
script("a launch after a reboot and a recreation", "ready", (d) =>
  d.launch({ disk: { [A]: folder("2", A, "9"), [C]: folder("31", C) } }),
);
script("a launch with a folder gone", "ready", async (d) => {
  await d.launch({ disk: { [A]: null } });
  await d.launch();
});
script("a launch with two folders gone", "ready", (d) =>
  d.launch({ disk: { [A]: null, [C]: null } }),
);
script("an unbound folder gone at launch", "ready", (d) =>
  d.launch({ disk: { [B]: null } }),
);
script("a folder reached through a link at launch", "ready", (d) =>
  d.launch({
    disk: { [C]: { device: "1", inode: "30", kind: "directory", real: B } },
  }),
);
for (const facts of [
  { agent: true },
  { connecting: true },
  { running: true },
  { closed: true },
] as const)
  script(`a launch while ${Object.keys(facts)[0]}`, "ready", (d) =>
    d.launch({ disk: { [A]: null }, facts }),
  );
script("a launch whose withdrawal is not written", "ready", (d) =>
  d.launch({ disk: { [A]: null }, faults: [save("withdraw")] }),
);
script("a launch whose withdrawal is not read back", "ready", (d) =>
  d.launch({ disk: { [A]: null }, faults: [readback("withdraw")] }),
);
script("a launch beside an unknown connector", "uncertain", (d) =>
  d.launch({ disk: { [A]: null } }),
);

// ---- the refusal codes ----

const codes = [
  "AUTHORITY_CAPABILITY_DENIED",
  "AUTHORITY_COMMAND_DENIED",
  "AUTHORITY_MUTATION_OWNERSHIP_DENIED",
  "AUTHORITY_PATH_DENIED",
  "COMPUTER_MUTATION_OPERATION_CONFLICT",
  "WORKSPACE_CHANGED_DURING_SNAPSHOT",
  "WORKSPACE_COMMAND_CANCELLED",
  "WORKSPACE_COMMAND_EXECUTABLE_UNTRUSTED",
  "WORKSPACE_COMMAND_OUTPUT_TOO_LARGE",
  "WORKSPACE_COMMAND_SANDBOX_UNAVAILABLE",
  "WORKSPACE_COMMAND_TIMEOUT",
  "WORKSPACE_COMMAND_UNSUPPORTED",
  "WORKSPACE_EDIT_NOT_UNIQUE",
  "WORKSPACE_EDIT_NO_MATCH",
  "WORKSPACE_FILE_TOO_LARGE",
  "WORKSPACE_GIT_ALTERNATES_UNSUPPORTED",
  "WORKSPACE_GIT_HEAD_UNBORN",
  "WORKSPACE_GIT_METADATA_NOT_APPROVED",
  "WORKSPACE_HELPER_FAILED",
  "WORKSPACE_INDEX_CHANGED_DURING_SNAPSHOT",
  "WORKSPACE_MUTATION_CONFLICT",
  "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  "WORKSPACE_NOT_A_FILE",
  "WORKSPACE_NOT_FOUND",
  "WORKSPACE_NOT_GIT_REPOSITORY",
  "WORKSPACE_NOT_TEXT",
  "WORKSPACE_PATH_REFUSED",
  "WORKSPACE_ROOT_CHANGED",
  "WORKSPACE_SEARCH_TIMEOUT",
  "WORKSPACE_SNAPSHOT_CLONE_UNSUPPORTED",
  "WORKSPACE_SNAPSHOT_CROSS_VOLUME",
  "WORKSPACE_SNAPSHOT_TOO_LARGE",
  "WORKSPACE_TRACKED_LIST_TOO_LARGE",
  "WORKSPACE_TRACKED_PATH_UNSUPPORTED",
  "",
  "SYNTHETIC_UNKNOWN_CODE",
];

describe("folder golden rows", () => {
  it("records every path of the desktop", { timeout: 300_000 }, async () => {
    const cases: Case[] = Object.entries(documents).map(([name, text]) => ({
      name: `document:${name}`,
      document: text,
      steps: [],
    }));
    for (const [name, document, run] of scripts) {
      const desktop = await Desktop.open(document, name);
      await run(desktop);
      await desktop.end();
      cases.push({ name, document, steps: desktop.steps });
    }
    expectGoldenTable("folder-cases", "farol.folder-cases.v1", cases);
  });

  it("records the refusal codes the renderer is given", () => {
    const commands = createWorkspaceCommands({
      configuration: () => null,
      configurationFailure: ((error: string) => error) as never,
      desktopGoCore: () => null,
      compiledGoCore: () => null,
      nativeWorkspace: {} as never,
      window: () => null,
      showOpenDialog: async () => ({ canceled: true, filePaths: [] }),
      env: {},
    });
    const rows = codes.map((code) => ({
      name: code,
      read: commands.workspaceReadFailure(code),
      command: commands.workspaceCommandFailure(code),
      mutation: commands.workspaceMutationFailure(code),
    }));
    expect(rows.length).toBe(codes.length);
    expectGoldenTable("folder-refusal-cases", "farol.folder-refusals.v1", rows);
  });
});
