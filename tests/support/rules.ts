// The desktop's settings owners as the product composes them: the real `farol
// serve`, built from this tree, over the real frames. The questions Go answers
// need no native launch; the settings document needs one over its state
// directory, as the desktop starts it. Both run on Linux too.
import { execFileSync } from "node:child_process";
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll } from "vitest";

import { spawnCore, type Client } from "../../apps/desktop/bridge/client";
import {
  SettingsPolicyBridge,
  type SettingsReply,
} from "../../apps/desktop/bridge/settings";
import type { SettingsRules } from "../../apps/desktop/configuration/policy";
import type { MutationResult } from "../../apps/desktop/configuration/input";
import {
  ProductConfigurationService,
  type ProductConfigurationDependencies,
  type SettingsLink,
  type ProductSettingsStore,
} from "../../apps/desktop/configuration/product";
import { openSettingsCore, writeSettings, type SettingsCore } from "./settings";

let binary: string | undefined;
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
    execFileSync("go", ["build", "-o", binary, "./cmd/farol"], {
      cwd: path.resolve(import.meta.dirname, "../.."),
    });
  }
  return binary;
}

// The first build may outlast a single test's time.
beforeAll(() => void executable(), 300_000);

afterAll(async () => {
  for (const core of [...cores]) await stopSettingsCore(core);
  await (await rules?.catch(() => undefined))?.close();
  rules = undefined;
  binary = undefined;
  for (const directory of directories.splice(0))
    rmSync(directory, { recursive: true, force: true });
}, 30_000);

export const goSettingsRules: SettingsRules = async (
  revision,
  facts,
  command,
) =>
  new SettingsPolicyBridge(
    await (rules ??= spawnCore(
      executable(),
      "settings-rules",
      "development",
      15_000,
    )),
  ).decide(revision, facts, command);

/** One core serving the settings document of a state directory. */
export async function startSettingsCore(
  stateDirectory: string,
  computerId?: string,
  options: Readonly<{ mutations?: boolean }> = {},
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
export class RuledConfigurationService extends ProductConfigurationService {
  private readonly stateRoot: string;
  private follower: Follower | undefined;
  core: SettingsCore | undefined;
  /** Stands in for the core's write of a stop's record. */
  stop: SettingsLink["stopped"] | undefined;
  /** Set to lose or spoil the answers of chosen changes. */
  intercept: ChangeFault | undefined;
  /** Stands around every write of the document, whatever asks for it. */
  around:
    | ((send: () => Promise<SettingsReply>) => Promise<SettingsReply>)
    | undefined;

  constructor(
    store: ProductSettingsStore,
    dependencies: ProductConfigurationDependencies = {},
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
            this.core!.documents.change(kind, now, input, revision),
          );
        return this.intercept
          ? this.intercept(kind, send, { now, input })
          : send();
      },
      custody: (call, body) => this.core!.documents.custody(call, body),
      clear: (id) => this.write(() => this.core!.documents.clear(id)),
      release: (id) => this.core!.documents.release(id),
      stopped: (input) =>
        this.stop?.(input) ??
        this.write(() => this.core!.documents.stopped(input)),
      follow: (...follower) => {
        this.follower = follower;
        this.core!.documents.follow(...follower);
      },
    });
  }

  /**
   * The connector record, written by the change Go's rules name. The desktop no
   * longer sends these: a test uses them to stand up a connector.
   */
  connectorRecord(kind: string, input: unknown): Promise<MutationResult> {
    return (
      this as unknown as {
        ask(kind: string, input: unknown): Promise<MutationResult>;
      }
    ).ask(kind, input);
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
