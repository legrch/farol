// The desktop's settings owners as the product composes them: the real `farol
// serve`, built from this tree, over the real frames. The questions Go answers
// need no native launch; the settings document needs one over its state
// directory, as the desktop starts it. Both run on Linux too.
import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import {
  existsSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll } from "vitest";

import { spawnCore, type Client } from "../../apps/desktop/bridge/client";
import type {
  OwnerAnswer,
  SettingsReply,
} from "../../apps/desktop/bridge/settings";
import type { ComputerSettingsPolicyResponse } from "../../apps/desktop/bridge/wire";
import {
  askFolder,
  type FolderName,
} from "../../apps/desktop/configuration/folder";
import type { MutationResult } from "../../apps/desktop/configuration/input";
import type {
  SettingsLink,
  ProductSettingsStore,
} from "../../apps/desktop/configuration/product";
import type { ProductSettings } from "../../src/pkg/product-settings/contract";
import {
  openSettingsCore,
  OwnerConfigurationService,
  recordedChanges,
  writeSettings,
  type SettingsCore,
} from "./settings";

// The parts of an answer that a stop's or a connector's record holds.
const STOP = ["revision", "step", "dropRuntime", "connector", "connect"];

/** A record, as Go's rules answer it, over a document held in memory. */
export function withRecord(
  settings: ProductSettings,
  patch: string,
): ProductSettings {
  const answer = JSON.parse(patch) as Record<string, any>;
  const other = Object.keys(answer).find((name) => !STOP.includes(name));
  if (other) throw new Error(`the answer holds ${other}`);
  const next = structuredClone(settings);
  if (answer.revision !== undefined) next.revision = answer.revision;
  Object.assign(next.setup.computer, answer.step);
  const connector = next.connectors.secureMcp as Record<string, unknown>;
  for (const [name, value] of Object.entries(answer.connector ?? {}))
    // The file leaves these out instead of holding null.
    if (
      value === null &&
      (name === "chatgptApp" || name === "appVerificationPending")
    )
      delete connector[name];
    else connector[name] = value;
  if (answer.dropRuntime) connector.runtime = null;
  if (answer.connect !== undefined) next.setup.connect = answer.connect;
  return next;
}

let binary: string | undefined;
let owner: string | undefined;
let rules: Promise<Client> | undefined;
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
}, 300_000);

afterAll(async () => {
  for (const core of [...cores]) await stopSettingsCore(core);
  await (await rules?.catch(() => undefined))?.close();
  rules = undefined;
  binary = undefined;
  owner = undefined;
  for (const directory of directories.splice(0))
    rmSync(directory, { recursive: true, force: true });
}, 30_000);

// The facts of one revision, under the names the file stores. A folder's
// continuity and the pending edit have owners of their own.
function settingsFacts(settings: ProductSettings): string {
  const { computerId, generation, name, commands, filePolicy, workspaces } =
    settings.computer;
  return JSON.stringify({
    revision: settings.revision,
    computer: {
      computerId,
      generation,
      name,
      commands,
      filePolicy,
      workspaces: workspaces.map(
        ({ continuity: _continuity, ...folder }) => folder,
      ),
    },
    step: settings.setup.computer,
    connector: settings.connectors.secureMcp,
    connect: settings.setup.connect,
  });
}

/**
 * One rule of Go's, asked over the wire. The product asks none of them: its
 * changes are commands that Go's owner of the document makes itself.
 */
export async function goSettingsRules(
  revision: number,
  facts: string,
  command: string,
): Promise<
  | Readonly<{ status: "answered"; patch: string }>
  | Readonly<{ status: "refused"; code: string }>
> {
  const client = await (rules ??= spawnCore(
    executable(),
    "settings-rules",
    "development",
    15_000,
  ));
  const outcome = await client.request(
    "computer.settings.policy",
    { revision: String(revision), facts, command },
    { id: randomUUID() },
  );
  if (outcome.status === "refused" && outcome.code !== undefined)
    return { status: "refused", code: outcome.code };
  if (outcome.status !== "ok")
    throw new Error(`the rules answered ${outcome.status}`);
  const answer = outcome.data as unknown as ComputerSettingsPolicyResponse;
  return { status: "answered", patch: answer.patch };
}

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

type Follower = Parameters<SettingsLink["follow"]>;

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
  private follower: Follower | undefined;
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
    this.stateRoot = (
      store as unknown as { options: { root: string } }
    ).options.root;
  }

  override async initialize(): Promise<void> {
    await super.initialize();
    if (this.core) return;
    await this.startCore();
    this.attachDocuments({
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
      follow: (...follower) => {
        this.follower = follower;
        this.core!.documents.follow(...follower);
      },
    });
  }

  /**
   * The connector record a test stands a connector up with. No desktop change
   * writes it: Go's rule decides the record, which is saved while no core holds
   * the file. A refusal is the rule's and writes nothing.
   */
  async connectorRecord(kind: string, input: unknown): Promise<MutationResult> {
    const held = this.snapshot();
    if (held.status !== "ready") throw new Error("settings missing");
    const refused = (error: string) =>
      ({ ok: false, error, snapshot: this.snapshot() }) as MutationResult;
    const ruling = await goSettingsRules(
      held.settings.revision,
      settingsFacts(held.settings),
      JSON.stringify({
        kind,
        now: (this as unknown as { now(): string }).now(),
        input,
      }),
    );
    if (ruling.status !== "answered") return refused(ruling.code);
    if (ruling.patch === "{}")
      return { ok: true, snapshot: this.snapshot() } as MutationResult;
    // Patched over the file's own members and spelled as Go spells the file.
    const file = path.join(this.stateRoot, "config.json");
    const saved = existsSync(file)
      ? (JSON.parse(readFileSync(file, "utf8")) as ProductSettings)
      : held.settings;
    const next = JSON.stringify(withRecord(saved, ruling.patch), null, 2);
    const reply = await this.write(async () => {
      await this.replace(`${next}\n`);
      return { status: "done" };
    });
    if (reply.status === "done")
      return { ok: true, snapshot: this.snapshot() } as MutationResult;
    return refused("SETTINGS_WRITE_FAILED");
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
    await this.startCore();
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
    if (this.follower) this.core.documents.follow(...this.follower);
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
