// The desktop's settings owner as the product composes it: the real `farol
// serve`, built from this tree, over the real frames. The settings document
// needs a native launch over its state directory, as the desktop starts it. It
// runs on Linux too.
import { execFileSync } from "node:child_process";
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll } from "vitest";

import type {
  OwnerAnswer,
  SettingsReply,
} from "../../apps/desktop/bridge/computer/settings";
import {
  askFolder,
  type FolderName,
} from "../../apps/desktop/configuration/computer/folder/link";
import type { MutationResult } from "../../apps/desktop/configuration/settings/input";
import type { SettingsLink } from "../../apps/desktop/configuration/product";
import {
  ProductSettingsStore,
  openSettingsCore,
  OwnerConfigurationService,
  recordedChanges,
  writeSettings,
  type SettingsCore,
} from "./settings";

let binary: string | undefined;
let owner: string | undefined;
const cores = new Set<SettingsCore>();
const directories: string[] = [];

function scratch(prefix: string): string {
  const directory = realpathSync(mkdtempSync(path.join(os.tmpdir(), prefix)));
  directories.push(directory);
  return directory;
}

function executable(): string {
  if (!binary) {
    binary = path.join(scratch("farol-rules-"), "farol");
    execFileSync("go", ["build", "-o", binary, "./apps/engine/cmd/farol"], {
      cwd: path.resolve(import.meta.dirname, "../.."),
    });
  }
  return binary;
}

// The owner of the document as a program of its own, for the changes that the
// product's route refuses. It runs while no core holds the file.
function settingsOwner(): string {
  if (!owner) {
    owner = path.join(scratch("farol-owner-"), "settings-owner");
    execFileSync(
      "go",
      ["build", "-o", owner, "./tests/fixtures/settings-owner"],
      { cwd: path.resolve(import.meta.dirname, "../..") },
    );
  }
  return owner;
}
/** The built core of this tree, for a test that runs one of its commands. */
export const goCoreExecutable = (): string => executable();

// The first build may outlast a single test's time.
beforeAll(() => {
  executable();
  settingsOwner();
  ProductSettingsStore.owner = settingsOwner;
}, 300_000);

export async function stopSettingsCores() {
  await Promise.all([...cores].map(stopSettingsCore));
}

afterAll(async () => {
  ProductSettingsStore.owner = undefined;
  await stopSettingsCores();
  binary = undefined;
  owner = undefined;
  for (const directory of directories.splice(0))
    rmSync(directory, { recursive: true, force: true });
}, 30_000);

type Engine = Readonly<{ executable: string; buildId: string }>;

/** The engine built as one build of the product, under a hex build id. */
export function buildEngine(directory: string, buildId: string): Engine {
  const built = path.join(directory, "farol");
  execFileSync(
    "go",
    [
      "build",
      "-ldflags",
      `-X github.com/legrch/farol/apps/engine/boot.BuildID=${buildId}`,
      "-o",
      built,
      "./apps/engine/cmd/farol",
    ],
    { cwd: path.resolve(import.meta.dirname, "../..") },
  );
  return { executable: built, buildId };
}

/** One core serving the settings document of a state directory. */
export async function startSettingsCore(
  stateDirectory: string,
  computerId?: string,
  options: Readonly<{ mutations?: boolean; untold?: boolean }> &
    Partial<Engine> = {},
): Promise<SettingsCore> {
  const core = await openSettingsCore({
    executable: executable(),
    stateDirectory,
    ...(computerId ? { computerId } : {}),
    ...options,
  });
  cores.add(core);
  return core;
}

export async function stopSettingsCore(core: SettingsCore): Promise<void> {
  if (cores.delete(core)) await core.close();
}

/** Answers one change in place of the core, or around it. */
export type ChangeFault = (
  kind: string,
  send: () => Promise<SettingsReply>,
  asked: Readonly<{ now: string; input: string }>,
) => Promise<SettingsReply>;

/**
 * The Settings service as the desktop composes it: started from the saved file,
 * then attached to a core over the same state directory.
 */
export class RuledConfigurationService extends OwnerConfigurationService {
  private readonly stateRoot: string;
  private followed = false;
  core: SettingsCore | undefined;
  /** What the core is started with, where this file's default does not do. */
  engine: Parameters<typeof startSettingsCore>[2];
  /** Set to lose or spoil the answers of chosen changes. */
  intercept: ChangeFault | undefined;
  /** Stands around every write of the document, whatever asks for it. */
  around:
    | ((send: () => Promise<SettingsReply>) => Promise<SettingsReply>)
    | undefined;

  constructor(
    store: ProductSettingsStore,
    dependencies: ConstructorParameters<
      typeof OwnerConfigurationService
    >[1] = {},
  ) {
    super(store, dependencies);
    this.stateRoot = store.options.root;
  }

  // Every core of this service in turn.
  private readonly documents: SettingsLink = {
    change: (kind, now, input, revision) => {
      const send = () =>
        this.write(() =>
          recordedChanges.has(kind)
            ? this.core!.documents.change(kind, now, input, revision)
            : this.owned(kind, now, input, revision),
        );
      return this.intercept
        ? this.intercept(kind, send, { now, input })
        : send();
    },
    custody: (call, body) => this.core!.documents.custody(call, body),
    settled: () => this.core!.documents.settled(),
    refresh: () => this.core!.documents.refresh(),
    follow: (...follower) => {
      this.followed = true;
      this.core!.documents.follow(...follower);
    },
  };

  override async initialize(): Promise<void> {
    await super.initialize();
    // The desktop starts no core over settings it cannot read.
    if (this.core || this.faulted) return;
    await this.startCore();
    this.attachDocuments(this.documents);
  }

  /** A connector record that no desktop change writes, as Go's owner makes it. */
  connectorRecord(kind: string, input: unknown): Promise<MutationResult> {
    return this.ask(kind, input);
  }

  /** Marks the Computer, as Go does for an edit that may have taken effect. */
  recordComputerMutationOutcomeUnknown(workspaceId: string) {
    return this.ask("uncertain", { workspaceId });
  }

  /** Records what runs, as Go's owner of the starts does. */
  recordSecureMcpRuntime(input: unknown) {
    return this.ask("observeRuntime", input);
  }

  /** Records the challenge of a start, as Go's owner of the starts does. */
  recordSecureMcpChallenge(input: unknown) {
    return this.ask("prepareChallenge", input);
  }

  /** Records the connector as stopped, as Go's own drains do. */
  recordSecureMcpStopped(
    refusal?:
      | "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE"
      | "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
    purpose: "stop" | "update" = "stop",
    revision?: number,
  ) {
    return this.ask("publishStop", { refusal, purpose, revision });
  }

  // One change by Go's owner of the document itself, between two cores. It is
  // judged by the owner's rules alone, not by the admission of a command.
  private async owned(
    kind: string,
    now: string,
    input: string,
    revision: number | undefined,
  ): Promise<SettingsReply> {
    await this.stopCore();
    const answer = execFileSync(settingsOwner(), [this.stateRoot], {
      input: JSON.stringify({ kind, now, input, revision }),
      encoding: "utf8",
    });
    // The engine refuses to start over a file this change found unreadable.
    await this.startCore().catch((error: unknown) => {
      if (
        !/native_profile_storage_invalid|SETTINGS_|CONFIG_RENAME_REQUIRED/u.test(
          String(error),
        )
      )
        throw error;
    });
    return JSON.parse(answer) as SettingsReply;
  }

  /** One folder command, asked of the core as the desktop asks it. */
  folder<A extends OwnerAnswer>(name: FolderName, body: object) {
    return askFolder<A>(this.core!.documents, name, body, 30_000);
  }

  private write(send: () => Promise<SettingsReply>): Promise<SettingsReply> {
    return this.around ? this.around(send) : send();
  }

  private async startCore(): Promise<void> {
    const snapshot = this.snapshot();
    this.core = await startSettingsCore(
      this.stateRoot,
      snapshot.status === "ready"
        ? snapshot.settings.computer.computerId
        : undefined,
      this.engine,
    );
    // A new core numbers its states from the start, so it is taken as a replacement.
    if (this.followed) await this.replaceDocuments(this.documents);
    await this.core.documents.publish();
  }

  /** Ends the core, as a lost or closed one would. */
  async stopCore(): Promise<void> {
    if (this.core) await stopSettingsCore(this.core);
  }

  /** As `seed`, with the bytes of the file given. */
  async replace(text: string): Promise<void> {
    await this.stopCore();
    writeFileSync(path.join(this.stateRoot, "config.json"), text);
    await this.startCore();
  }

  /** Replaces the saved document while no core holds it, then starts one. */
  async seed(document: unknown): Promise<void> {
    await this.stopCore();
    writeSettings(this.stateRoot, document);
    await this.startCore();
  }
}
