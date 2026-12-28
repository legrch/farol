// One real `farol serve` over a state directory: the settings document as the
// desktop's core serves it, with a disposable native profile of its own.
import { AsyncLocalStorage } from "node:async_hooks";
import { randomUUID } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

import type { Client } from "../../apps/desktop/bridge/client";
import { unstatedProfile } from "../../apps/desktop/bridge/handshake";
import { spawnCore } from "../../apps/desktop/bridge/spawn";
import {
  changeAuthority,
  type AuthorityReply,
} from "../../apps/desktop/bridge/computer/authority";
import { recordedComputerId } from "../../apps/desktop/bridge/release/storage";
import { SettingsDocuments } from "../../apps/desktop/bridge/computer/settings";
import type {
  ComputerAuthorityChange,
  SettingsDocumentState,
} from "../../apps/desktop/bridge/wire";
import type {
  MutationResult,
  ProductConfigurationDependencies,
} from "../../apps/desktop/configuration/input";
import {
  ProductConfigurationService,
  type ProductSettingsStore,
  type SettingsLink,
} from "../../apps/desktop/configuration/product";
import type {
  WorkspaceGitMetadata,
  WorkspaceRootIdentity,
} from "../../apps/desktop/ipc/configuration/contract";

export type SettingsCore = Readonly<{
  client: Client;
  documents: SettingsDocuments;
  /** Every newer state, as the desktop's authority sees it. */
  served: SettingsDocumentState[];
  /** The disposable native profile the core was started over. */
  profileRoot: string;
  /** Ends the core and removes its profile. */
  close: () => Promise<void>;
}>;

// The user's temporary directory on macOS. On Linux that is the shared sticky
// /tmp, which no profile may have as an ancestor, so it is below the checkout.
// A bundled journey has no module directory to find the checkout from, so it
// names a parent of its own.
export function profileParent(given?: string): string {
  if (given) return given;
  if (process.platform !== "linux") return fs.realpathSync(os.tmpdir());
  const parent = path.resolve(import.meta.dirname, "../../_output/tmp");
  fs.mkdirSync(parent, { recursive: true, mode: 0o700 });
  return parent;
}

// The Computer a start over this state directory names, as the desktop does:
// the profile's, else the saved document's, else a new one.
function computerOf(state: string): string {
  const recorded = recordedComputerId(state);
  if (recorded) return recorded;
  try {
    const saved = JSON.parse(
      fs.readFileSync(path.join(state, "config.json"), "utf8"),
    ) as { computer?: { computerId?: unknown } };
    if (typeof saved.computer?.computerId === "string")
      return saved.computer.computerId;
  } catch {
    // No document, or one the engine will refuse.
  }
  return randomUUID();
}

// The core running over each state directory. A state directory holds one
// profile, so a new start ends the earlier one first.
const running = new Map<string, () => Promise<void>>();

export async function openSettingsCore(
  input: Readonly<{
    executable: string;
    stateDirectory: string;
    buildId?: string;
    computerId?: string;
    home?: string;
    /** Serves guarded edits, as a profile with mutation storage does. */
    mutations?: boolean;
    /** Leaves the core as it starts, for a desktop that pushes what it knows. */
    untold?: boolean;
  }>,
): Promise<SettingsCore> {
  fs.mkdirSync(input.stateDirectory, { recursive: true, mode: 0o700 });
  const state = fs.realpathSync(input.stateDirectory);
  await running.get(state)?.();
  // The engine makes its profile there; closing removes it again.
  const root = path.join(state, "go-core");
  const client = await spawnCore(
    input.executable,
    unstatedProfile,
    input.buildId ?? "development",
    15_000,
    {
      stateDirectory: state,
      home: fs.realpathSync(input.home ?? os.homedir()),
      ownerId: "owner-desktop",
      computerId: input.computerId ?? computerOf(state),
      // Mutation storage is bound to one host and one child of it.
      ...(input.mutations
        ? { hostLifetimeId: randomUUID(), childLaunchId: randomUUID() }
        : {}),
    },
  );
  if (!input.untold) await tellCore(client, 1);
  const served: SettingsDocumentState[] = [];
  const documents = new SettingsDocuments(client, (state) =>
    served.push(state),
  );
  let ended: Promise<void> | undefined;
  const close = () =>
    (ended ??= (async () => {
      // Closing ends the wait; a stop alone would sit out its deadline.
      const stopped = documents.stop().catch(() => undefined);
      // An engine that may still run keeps its profile and its place: no later
      // start over this directory can take either.
      await client.close();
      await stopped;
      fs.rmSync(root, { recursive: true, force: true });
      running.delete(state);
    })());
  running.set(state, close);
  return { client, profileRoot: root, served, documents, close };
}

/**
 * What the desktop knows, for a core that no desktop pushes to: nothing is under
 * way, or Quit began. Until it is told, a core admits no change of the key or the
 * folders. A push counts only over an older counter.
 */
export async function tellCore(
  client: Pick<Client, "request">,
  counter: number,
  quit = false,
): Promise<void> {
  const told = await client.request(
    "computer.desktop.facts",
    {
      counter: String(counter),
      quit,
      update: false,
      agent: false,
      configuring: false,
      fresh: false,
    },
    { id: randomUUID(), operationId: randomUUID() },
  );
  if (told.status !== "ok") throw new Error("desktop facts not taken");
}

/** The document as Go leaves it, put there while no core holds it. */
export function writeSettings(stateDirectory: string, document: unknown): void {
  fs.mkdirSync(stateDirectory, { recursive: true, mode: 0o700 });
  // Replaced as Go replaces it: a new private file renamed over the old one.
  const temporary = path.join(stateDirectory, `.config.${randomUUID()}.tmp`);
  fs.writeFileSync(temporary, JSON.stringify(document), { mode: 0o600 });
  fs.renameSync(temporary, path.join(stateDirectory, "config.json"));
}

/**
 * The changes Go reads from the desktop's settings route. It refuses every
 * other kind there: they belong to the owners of the authority, the key, the
 * connector and the edits.
 */
export const recordedChanges: ReadonlySet<string> = new Set([
  "general",
  "visitStep",
  "journey",
  "observeChatGpt",
  "capture",
  "selectClient",
  "selectApp",
  "codexHost",
  "codexHostFailure",
]);

const members = (value: unknown): Record<string, unknown> =>
  value !== null && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : { value };

/**
 * The settings of a test that stands a state up: beside what the desktop records
 * itself it has the changes that other owners of Go make. What they are asked
 * of is the link's to say: `approving` here, the owner itself in `rules.ts`.
 */
export class OwnerConfigurationService extends ProductConfigurationService {
  private readonly clock: () => string;
  private readonly newId: () => string;
  private readonly home: string;

  constructor(
    store: ProductSettingsStore,
    dependencies: ProductConfigurationDependencies &
      // The owner's home, whose credential stores can never be approved.
      Readonly<{ homeDirectory?: string }> = {},
  ) {
    super(store, dependencies);
    this.clock = dependencies.now ?? (() => new Date().toISOString());
    this.newId = dependencies.id ?? randomUUID;
    this.home = dependencies.homeDirectory ?? os.homedir();
  }

  // The revision a change was decided over. The desktop sends none, so it is put
  // in where the change leaves for its owner.
  private readonly over = new AsyncLocalStorage<number | undefined>();

  private askOver(
    revision: number | undefined,
    kind: string,
    input: unknown,
  ): Promise<MutationResult> {
    return this.over.run(revision, () => this.ask(kind, input));
  }

  private revised(link: SettingsLink): SettingsLink {
    return {
      change: (kind, now, input) =>
        link.change(kind, now, input, this.over.getStore()),
      custody: (call, body) => link.custody(call, body),
      settled: () => link.settled(),
      follow: (...follower) => link.follow(...follower),
    };
  }

  override attachDocuments(link: SettingsLink, announced?: () => void): void {
    super.attachDocuments(this.revised(link), announced);
  }

  override replaceDocuments(
    link: SettingsLink,
    announced?: () => void,
  ): Promise<void> {
    return super.replaceDocuments(this.revised(link), announced);
  }

  private shownRevision(): number | undefined {
    const shown = this.snapshot();
    return shown.status === "ready" ? shown.settings.revision : undefined;
  }

  async addReadonlyWorkspace(input: unknown): Promise<MutationResult> {
    return this.addWorkspace(input, "read");
  }

  async addWorkspace(
    input: unknown,
    access: "read" | "write",
  ): Promise<MutationResult> {
    return this.ask("add", {
      ...members(input),
      id: this.newId(),
      home: this.home,
      access,
    });
  }

  async renameComputer(input: unknown): Promise<MutationResult> {
    return this.ask("rename", { name: input });
  }

  async removeWorkspace(workspaceId: string): Promise<MutationResult> {
    return this.ask("remove", { workspaceId });
  }

  async updateWorkspaceExclusions(
    workspaceId: string,
    input: unknown,
  ): Promise<MutationResult> {
    return this.ask("exclude", { workspaceId, excludedPaths: input });
  }

  async updateWorkspaceAccess(
    workspaceId: string,
    access: "read" | "write",
  ): Promise<MutationResult> {
    return this.ask("access", { workspaceId, access });
  }

  async updateWorkspaceGitHistory(
    workspaceId: string,
    approved: boolean,
  ): Promise<MutationResult> {
    return this.ask("history", { workspaceId, approved });
  }

  async updateComputerCommands(input: unknown): Promise<MutationResult> {
    return this.ask("commands", { commands: input });
  }

  async updateComputerFilePolicy(input: unknown): Promise<MutationResult> {
    return this.ask("policy", { filePolicy: input });
  }

  async recordFolderAccessCheck(
    workspaceId: string,
    expectedGeneration: number,
    buildId: string,
    rootIdentity: WorkspaceRootIdentity,
    success: boolean,
    issuedCheckId?: string,
    writableByOthers?: true,
  ): Promise<MutationResult> {
    return this.ask("check", {
      workspaceId,
      expectedGeneration,
      buildId,
      checkId: issuedCheckId,
      rootIdentity,
      success,
      writableByOthers,
      at: this.clock(),
    });
  }

  // Owner verification is when a workspace's folder is bound.
  async recordComputerVerification(
    workspaceId: string,
    input: unknown,
    observed: Readonly<{
      rootIdentity: WorkspaceRootIdentity;
      checkId?: string;
      gitMetadata?: WorkspaceGitMetadata | null;
      writableByOthers?: true;
      expectedGeneration?: number;
      expectedRoot?: string;
      expectedRevision?: number | undefined;
    }>,
  ): Promise<MutationResult> {
    const at = this.clock();
    return this.askOver(observed.expectedRevision, "verify", {
      ...members(input),
      workspaceId,
      checkId: observed.checkId,
      checkedAt: at,
      verifiedAt: at,
      rootIdentity: observed.rootIdentity,
      writableByOthers: observed.writableByOthers,
      expectedGeneration: observed.expectedGeneration,
      expectedRoot: observed.expectedRoot,
      gitMetadata: observed.gitMetadata,
    });
  }

  async recordCodexTaskRoute(
    input: unknown,
    expectedRevision?: number,
  ): Promise<MutationResult> {
    return this.askOver(
      expectedRevision ?? this.shownRevision(),
      "codexRoute",
      input,
    );
  }

  async clearCodexTaskRoute(): Promise<MutationResult> {
    return this.ask("clearCodexRoute", {});
  }

  async clearCodexHost(): Promise<MutationResult> {
    return this.ask("clearCodexHost", {});
  }
}

const commands: Readonly<Record<string, string>> = {
  rename: "computer.rename",
  remove: "computer.remove-workspace",
  exclude: "computer.update-exclusions",
  access: "computer.update-access",
  history: "computer.update-git-history",
  commands: "computer.update-commands",
  policy: "computer.update-file-policy",
  keep: "computer.keep-settings",
  clearCodexRoute: "host.clear-codex-tasks",
  clearCodexHost: "host.remove-codex",
};

// One change as a command of the owner. Go measures what a folder is.
function commanded(
  kind: string,
  now: string,
  input: string,
  revision: number | undefined,
): ComputerAuthorityChange {
  const value = JSON.parse(input) as Record<string, any>;
  if (kind === "add")
    return {
      command: JSON.stringify({
        kind: "computer.add-workspace",
        access: value.access,
      }),
      add: {
        picked: {
          answer: "chosen",
          root: value.root,
          label: value.label,
          identity: value.rootIdentity,
        },
        access: value.access,
      },
    };
  if (kind === "verify")
    return {
      command: JSON.stringify({
        kind: "computer.verify-workspace",
        workspaceId: value.workspaceId,
      }),
      verify: { workspaceId: value.workspaceId },
    };
  const command = commands[kind];
  if (!command) throw new Error(`no command of the owner makes ${kind}`);
  return {
    command: JSON.stringify({ kind: command, ...value }),
    change: {
      kind,
      now,
      input,
      ...(revision === undefined ? {} : { revision: String(revision) }),
    },
  };
}

/**
 * A core's documents as the settings of a test ask them: a change of the
 * authority is asked of its owner, as the desktop asks it. The core has to be
 * told first what the desktop knows, and the folder has to exist.
 */
export function approving(documents: SettingsDocuments): SettingsLink {
  return {
    change: async (kind, now, input, revision) => {
      if (recordedChanges.has(kind))
        return documents.change(kind, now, input, revision);
      const { answer: _, ...reply }: AuthorityReply = await changeAuthority(
        documents,
        commanded(kind, now, input, revision),
      );
      return reply;
    },
    custody: (call, body) => documents.custody(call, body),
    settled: () => documents.settled(),
    follow: (...follower) => documents.follow(...follower),
  };
}
