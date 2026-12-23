// The connector key and the app verification as the desktop runs them today,
// recorded as golden rows that Go replays (`tests/integration/custody`):
// every command must answer the same code, call the settings, the key file, the
// claims and the proof in the same order, and leave the same bytes. The real
// connector coordinator, verification, check, settings service, key file and
// claim run over temporary folders, with Go's core as the settings writer. No
// tunnel, browser or account is involved.
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll, describe, it, vi } from "vitest";

import { createConfigurationConnector } from "../../apps/desktop/configuration/connector";
import {
  settingsCommand,
  type SettingsChange,
} from "../../apps/desktop/configuration/policy";
import { ProductSettingsStore } from "../../apps/desktop/configuration/product";
import {
  confirmSeparateAppVerificationAttempt,
  connectorAppVerificationAttemptExists,
  prepareConnectorAppVerificationAttempt,
} from "../../apps/desktop/connector/attempt";
import { createConnectorCheck } from "../../apps/desktop/connector/check";
import { PrivateConnectorKeyStore } from "../../apps/desktop/connector/key";
import { connectorVerificationProof } from "../../apps/desktop/connector/proof";
import { createConnectorVerify } from "../../apps/desktop/connector/verify";
import { DesktopAdmission } from "../../apps/desktop/host/admission";
import { AuthorityTransitionReservation } from "../../apps/desktop/host/transition";
import {
  ProductConfigurationResultSchema,
  type ProductSettings,
} from "../../src/pkg/product-settings/contract";
import {
  fixtureBuildId,
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../fixtures/guided-onboarding";
import { expectGoldenTable } from "../support/golden";
import { RuledConfigurationService, type ChangeFault } from "../support/rules";

const NOW = "2026-10-04T09:00:00.000Z";
const ATTEMPT = "00000000-0000-4000-8000-0000000000aa";
const CHALLENGE = "c".repeat(64);
const RECEIPT = "d".repeat(64);
const RUNTIME = "b".repeat(64);
const APP = "Fixture app";
const TUNNEL = "tunnel_ui_fixture";
const KEY = "fixture-runtime-key-000000000000";
const NEXT_KEY = "fixture-runtime-key-111111111111";
const OTHER_KEY = "fixture-runtime-key-222222222222";

const sha = (bytes: string | Buffer) =>
  createHash("sha256").update(bytes).digest("hex").slice(0, 16);

// ---- starting documents ----

function document(change: (settings: any) => void = () => {}): string {
  const settings = guidedSettingsFixture() as any;
  settings.connectors.secureMcp.chatgptApp = {
    name: APP,
    tunnelId: TUNNEL,
    connectorGeneration: 1,
  };
  change(settings);
  return `${JSON.stringify(settings, null, 2)}\n`;
}

function challenged(settings: any): void {
  const connector = settings.connectors.secureMcp;
  connector.attachment = null;
  connector.challenge = {
    value: "00000000-0000-4000-8000-000000000003",
    challengeSha256: CHALLENGE,
    runtimeGeneration: RUNTIME,
    computerGeneration: 1,
    buildId: fixtureBuildId,
    preparedAt: NOW,
  };
}

function pending(settings: any): void {
  challenged(settings);
  settings.connectors.secureMcp.appVerificationPending = true;
  settings.setup.connect = {
    ...settings.setup.connect,
    verified: null,
    outcomeUnknown: true,
  };
}

const documents = {
  ready: document(),
  challenge: document(challenged),
  pending: document(pending),
  // Marked pending without the flag: only the rule refuses this one.
  marked: document((s) => {
    s.connectors.secureMcp.appVerificationPending = true;
  }),
  unknown: document((s) => {
    s.connectors.secureMcp.runtime.state = "outcome_unknown";
    s.connectors.secureMcp.attachment = null;
    s.setup.connect = {
      ...s.setup.connect,
      verified: null,
      outcomeUnknown: true,
    };
  }),
  bare: document((s) => {
    challenged(s);
    s.computer.workspaces = [];
    s.setup.computer = { ...s.setup.computer, verified: null };
  }),
} as const;

type Fault = Readonly<{ on: string; kind: "save" | "readback" }>;
type Step = {
  op: string;
  a?: Record<string, unknown>;
  faults?: readonly Fault[] | undefined;
  /** What else happens while the call is under way. */
  during?: string | undefined;
  /** The writes another writer made meanwhile: a rule's command, or general. */
  w?: unknown[];
  r: string;
  e: string[];
  /** Digests of config.json and of the key file; empty where there is none. */
  d: string;
  k: string;
  /** The claims on disk, by name. */
  c: Record<string, string>;
  /** What the owner can still settle. */
  v: unknown;
};
type Setup = Readonly<{
  document: keyof typeof documents;
  key?: string;
  claim?: string;
  openClaims?: boolean;
  stopped?: boolean;
  running?: boolean;
  unresolved?: boolean;
}>;
type Case = { name: string; setup?: Setup; text?: string; steps: Step[] };

// ---- faults ----

let running: Desktop | undefined;
const rename = fs.rename.bind(fs);
beforeAll(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date(NOW));
  vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
    await rename(from, to);
    const desktop = running;
    if (!desktop) return;
    if (String(to).endsWith("control-plane-api-key") && desktop.afterRename) {
      desktop.afterRename = false;
      throw new Error("SYNTHETIC_AFTER_RENAME");
    }
  });
});
const roots: string[] = [];
afterAll(async () => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

const recorded: Record<string, string> = {
  beginSecureMcpCredentialChange: "begin",
  completeSecureMcpCredentialChange: "complete",
  releaseSecureMcpCredentialChange: "release",
  recordSecureMcpCredential: "credential",
  configureSecureMcpTunnel: "tunnel",
  recordSecureMcpAppPending: "pending",
  clearSecureMcpAppPendingBeforeSubmit: "clear",
  recordSecureMcpAttachment: "attach",
};

// The writes Go settles a credential with.
const settlements = new Set(["completeCredential", "releaseCredential"]);

/** One desktop process over one state folder, restarted by `restart`. */
class Desktop {
  service!: RuledConfigurationService;
  private connector!: ReturnType<typeof createConfigurationConnector>;
  private keys!: PrivateConnectorKeyStore;
  readonly steps: Step[] = [];
  private events: string[] = [];
  private faults: readonly Fault[] = [];
  private during: string | undefined;
  private saveFails = false;
  private writes: unknown[] = [];
  private capturing = false;
  private readback = false;
  afterRename = false;

  private constructor(
    readonly root: string,
    readonly setup: Setup,
  ) {}

  get keyRoot(): string {
    return path.join(this.root, "private");
  }
  get claimRoot(): string {
    return path.join(this.root, "claims");
  }

  static async open(setup: Setup): Promise<Desktop> {
    const root = await fs.realpath(
      await fs.mkdtemp(path.join(os.tmpdir(), "farol-connector-")),
    );
    roots.push(root);
    const desktop = new Desktop(root, setup);
    await fs.mkdir(path.join(root, "state"), { mode: 0o700 });
    await fs.writeFile(
      path.join(root, "state", "config.json"),
      documents[setup.document],
      { mode: 0o600 },
    );
    await fs.mkdir(desktop.keyRoot, { mode: 0o700 });
    await fs.mkdir(desktop.claimRoot, { mode: 0o700 });
    if (setup.key !== undefined)
      await fs.writeFile(
        path.join(desktop.keyRoot, "control-plane-api-key"),
        setup.key,
        { mode: 0o600 },
      );
    if (setup.claim !== undefined)
      await fs.writeFile(
        path.join(desktop.claimRoot, `app-verification-${setup.claim}.json`),
        "partial",
        { mode: 0o600 },
      );
    if (setup.openClaims) await fs.chmod(desktop.claimRoot, 0o750);
    running = desktop;
    await desktop.start();
    return desktop;
  }

  // The writer's answer to one change: not written, or written with its first
  // readback lost. A settlement takes the second reading as its proof; any
  // other such write is unknown.
  private readonly answered: ChangeFault = async (kind, send, asked) => {
    if (this.capturing && kind !== "general")
      this.writes.push({
        c: settingsCommand({
          kind,
          // The rows name a time only for the rule that reads one.
          now: kind === "prepareChallenge" ? asked.now : "",
          input: JSON.parse(asked.input),
        } as SettingsChange),
      });
    if (this.saveFails) {
      this.saveFails = false;
      return { status: "refused", code: "SETTINGS_WRITE_FAILED" };
    }
    const lost = this.readback && !settlements.has(kind);
    this.readback = false;
    const reply = await send();
    return lost ? { status: "unknown", code: "SETTINGS_WRITE_FAILED" } : reply;
  };

  /** Ends the core of this process. */
  async close(): Promise<void> {
    await this.service?.stopCore();
  }

  private async start(): Promise<void> {
    await this.close();
    this.service = new RuledConfigurationService(
      new ProductSettingsStore({ root: path.join(this.root, "state") }),
      { now: () => NOW },
    );
    this.service.intercept = this.answered;
    for (const [method, event] of Object.entries(recorded)) {
      const target = this.service as unknown as Record<
        string,
        (...args: unknown[]) => Promise<unknown>
      >;
      const original = target[method]!.bind(this.service);
      target[method] = async (...args: unknown[]) => {
        this.events.push(event);
        for (const fault of this.faults)
          if (fault.on === event) {
            if (fault.kind === "save") this.saveFails = true;
            else this.readback = true;
          }
        return original(...args);
      };
    }
    await this.service.initialize();

    this.keys = new PrivateConnectorKeyStore(
      { root: this.keyRoot },
      {
        beforeCommit: async () => {
          if (this.during === "key-kept") throw new Error("SYNTHETIC_KEPT");
          if (this.during === "key-unknown") this.afterRename = true;
          // Another writer of this process takes its own turn in between.
          if (this.during === "another-change")
            await this.meanwhile(() => this.general());
          // A file that moved on behind the service's back.
          if (this.during === "file-moved") {
            const file = path.join(this.root, "state", "config.json");
            const text = await fs.readFile(file, "utf8");
            await fs.writeFile(
              file,
              text.replace(
                '"sidebarDefault": "full"',
                '"sidebarDefault": "rail"',
              ),
            );
          }
        },
      },
    );
    for (const method of ["status", "digest", "store"] as const) {
      const target = this.keys as unknown as Record<
        string,
        (...args: unknown[]) => Promise<unknown>
      >;
      const original = target[method]!.bind(this.keys);
      target[method] = async (...args: unknown[]) => {
        this.events.push(`key:${method}`);
        return original(...args);
      };
    }
    this.connector = createConfigurationConnector(this.connectorPorts());
  }

  private async general(): Promise<void> {
    const general = {
      openAtLaunch: "home",
      sidebarDefault: "full",
      activityDetail: "technical",
    } as const;
    if (this.capturing) this.writes.push({ general });
    const result = await this.service.updateGeneral(general);
    if (!result.ok) throw new Error(result.error);
  }

  /** Writes of another writer, which are not calls of the owner under record. */
  private async meanwhile(write: () => Promise<unknown>): Promise<void> {
    const held = this.events.length;
    this.capturing = true;
    try {
      await write();
    } finally {
      this.capturing = false;
      this.events.length = held;
    }
  }

  private runtime() {
    return {
      hasUnresolvedEffect: () => this.setup.unresolved === true,
      isRunning: () => this.setup.running === true,
    };
  }

  private failure(error: string) {
    return ProductConfigurationResultSchema.parse({
      ok: false,
      error,
      snapshot: this.service.snapshot(),
    });
  }

  private connectorPorts(): any {
    const desktopAdmission = admission();
    const self = this;
    return {
      configuration: () => self.service,
      connectorCredentialStore: () => self.keys,
      secureMcpConnectorRuntime: () => self.runtime(),
      desktopGoCore: () => ({
        observeOriginalStop: async () => ({ restricted: false }),
      }),
      buildIdentity: () => ({ buildId: fixtureBuildId }),
      desktopAdmission,
      authorityTransitions: new AuthorityTransitionReservation(),
      setActiveAuthorityChangeKind: () => {},
      observeConnectorStart: (work: () => Promise<unknown>) => work(),
      startAdmittedSecureMcpConnector: async () =>
        self.failure("CONNECTOR_START_FAILED"),
      configureAdmittedProduct: (command: any) =>
        self.connector.configureAdmittedConnector(command),
      deliverConfigurationReply: (_kind: string, value: unknown) => value,
      configurationFailure: (code: string) => self.failure(code),
    };
  }

  private async claims(): Promise<Record<string, string>> {
    const found: Record<string, string> = {};
    const names = await fs.readdir(this.claimRoot);
    for (const name of names.sort())
      found[name] = (
        await fs.readFile(path.join(this.claimRoot, name), "utf8")
      ).replace(/"attemptId":"[0-9a-f-]{36}"/u, `"attemptId":"${ATTEMPT}"`);
    return found;
  }

  private async observe(
    op: string,
    r: string,
    extra: Readonly<{
      a?: Record<string, unknown>;
      faults?: readonly Fault[] | undefined;
      during?: string | undefined;
    }>,
  ): Promise<void> {
    const digest = async (file: string) =>
      fs.readFile(file).then(sha, () => "");
    this.steps.push({
      op,
      ...(extra.a ? { a: extra.a } : {}),
      ...(extra.faults ? { faults: extra.faults } : {}),
      ...(extra.during ? { during: extra.during } : {}),
      ...(this.writes.length ? { w: this.writes } : {}),
      r,
      e: this.events,
      d: await digest(path.join(this.root, "state", "config.json")),
      k: await digest(path.join(this.keyRoot, "control-plane-api-key")),
      c: await this.claims(),
      v: this.connector.credentialRecovery(),
    });
    this.events = [];
    this.writes = [];
  }

  private arm(
    options: Readonly<{
      faults?: readonly Fault[] | undefined;
      during?: string | undefined;
    }>,
  ) {
    this.events = [];
    this.faults = options.faults ?? [];
    this.during = options.during;
  }

  private disarm() {
    this.faults = [];
    this.during = undefined;
    this.saveFails = this.readback = this.afterRename = false;
  }

  async configure(
    a: Readonly<{ tunnelId: string; key: string | null }>,
    options: Readonly<{
      faults?: readonly Fault[] | undefined;
      during?: string | undefined;
    }> = {},
  ): Promise<void> {
    this.arm(options);
    const result = await this.connector.configureAdmittedConnector({
      kind: "connector.configure",
      tunnelId: a.tunnelId,
      runtimeKey: a.key,
    });
    this.disarm();
    await this.observe("configure", result.ok ? "ok" : result.error, {
      a,
      ...options,
    });
  }

  /** The key step of Save and connect, which names the recovery it means. */
  async setupSave(
    a: Readonly<{
      tunnelId: string;
      key: string;
      recovery?: Readonly<{
        generation: number;
        revision: number;
        tunnelId: string | null;
      }>;
    }>,
  ): Promise<void> {
    this.arm({});
    const result = await this.connector.configureSaveAndConnect({
      kind: "connector.save-and-connect",
      operationId: "11111111-1111-4111-8111-111111111111",
      buildId: fixtureBuildId,
      tunnelId: a.tunnelId,
      runtimeKey: a.key,
      ...(a.recovery ? { recovery: a.recovery } : {}),
    });
    this.disarm();
    // A save that was accepted goes on to Start, whose refusal is not this
    // row's answer.
    const code = result.ok ? "ok" : result.error;
    await this.observe(
      "setup",
      code === "CONNECTOR_START_FAILED" ? "ok" : code,
      { a },
    );
  }

  async restart(): Promise<void> {
    this.arm({});
    await this.start();
    await this.observe("restart", "ok", {});
  }

  /** Another writer moves the document. */
  async write(): Promise<void> {
    this.arm({});
    await this.meanwhile(() => this.general());
    await this.observe("write", "ok", {});
  }

  settings(): ProductSettings {
    const snapshot = this.service.snapshot();
    if (snapshot.status !== "ready") throw new Error("settings unavailable");
    return snapshot.settings;
  }

  // ---- the app verification ----

  private core(proof: () => unknown) {
    const binding = {
      buildId: fixtureBuildId,
      profileId: "profile",
      backendGeneration: "backend",
      runtimeId: "runtime",
      connectorGeneration: String(
        this.settings().connectors.secureMcp.generation,
      ),
    };
    return {
      observeComputerConnectorVerification: async () => {
        const found = proof() as Record<string, unknown> | null;
        return found === null ? { binding } : { binding, ...found };
      },
    };
  }

  /**
   * One verification whose route claims at its dispatch intent. It then either
   * stops before sending, which clears, or ends unknown, which leaves the claim.
   */
  async verify(
    options: Readonly<{
      separate?: boolean;
      route: "stopped" | "sent";
      faults?: readonly Fault[] | undefined;
      /** The owner moves the document before the dispatch intent. */
      moved?: "claim" | "clear";
    }>,
  ): Promise<void> {
    this.arm({ faults: options.faults });
    const settings = this.settings();
    const connector = settings.connectors.secureMcp;
    const workspaceId = settings.computer.workspaces.length
      ? fixtureWorkspaceId
      : null;
    const scope = {
      tunnelId: connector.tunnelId!,
      connectorGeneration: connector.generation,
      computerGeneration: settings.computer.generation,
      runtimeGeneration: RUNTIME,
      challengeSha256: CHALLENGE,
      buildId: fixtureBuildId,
      workspaceId,
      appName: APP,
    };
    const separate = options.separate
      ? { ownerAuthorized: true as const, ...scope }
      : undefined;
    let claimed = false;
    const a = { scope, separate: options.separate === true };
    const move = () =>
      this.meanwhile(async () => {
        await this.general();
        await this.service.recordSecureMcpCredential("missing");
      });
    const owner = {
      isDestroyed: () => false,
      webContents: { isDestroyed: () => false, send: () => {} },
    };
    const core = this.core(() => null);
    const desktopAdmission = admission();
    const verify = createConnectorVerify({
      configuration: () => this.service,
      chatGptRoute: () => ({
        loadState: () => "loaded",
        runReadonlyTask: async (
          _prompt: string,
          _files: unknown[],
          hooks: { onDispatchIntent?: () => Promise<void> },
        ) => {
          if (options.moved === "claim") {
            await move();
            this.events = [];
          }
          let answer = "ok";
          try {
            await hooks.onDispatchIntent?.();
          } catch (error) {
            answer = (error as Error).message;
          }
          claimed = true;
          await this.observe("claim", answer, {
            a,
            ...(options.faults ? { faults: options.faults } : {}),
            ...(options.moved === "claim" ? { during: "moved" } : {}),
          });
          if (options.moved === "clear") await move();
          return {
            state:
              options.route === "stopped"
                ? "failed_before_submit"
                : "outcome_unknown",
          };
        },
      }),
      secureMcpConnectorRuntime: () => this.runtime(),
      desktopGoCore: () => core,
      window: () => owner,
      selectedTaskId: () => "",
      desktopAdmission,
      buildIdentity: { buildId: fixtureBuildId },
      runtimeEnvironment: "test",
      randomUUID: () => ATTEMPT,
      statePaths: () => ({ secureMcpLaunch: this.claimRoot }),
      configurationFailure: (code: string) => this.failure(code),
      embeddedBrowserEnabled: () => true,
      chatGptTaskAdmissionReady: () => true,
      showMessageBox: async () => ({ response: 1 }),
      connectorCheck: () => ({}),
      connectorConnection: { sample: async () => ({}) },
      currentConnectionStatus: () => {},
      connectorVerificationProof,
      connectorAppVerificationAttemptExists: async (
        root: string,
        of: string,
      ) => {
        this.events.push("claim:exists");
        return connectorAppVerificationAttemptExists(root, of);
      },
      confirmSeparateAppVerificationAttempt,
      prepareConnectorAppVerificationAttempt: (
        root: string,
        of: string,
        record: () => Promise<boolean>,
        attempt?: Parameters<typeof prepareConnectorAppVerificationAttempt>[3],
      ) =>
        prepareConnectorAppVerificationAttempt(
          root,
          of,
          async () => {
            this.events.push("claim:create");
            return record();
          },
          attempt,
        ),
      prepareConnectorCheckDocument: async () => ({ ready: true }),
      waitForConnectorAppReceipt: async () => null,
    } as any);
    const result = await verify.verifySecureMcpApp(separate);
    const code = result.ok ? "ok" : result.error;
    this.disarm();
    if (!claimed) {
      await this.observe("claim", code, {
        a,
        ...(options.faults ? { faults: options.faults } : {}),
      });
      return;
    }
    if (options.route === "sent") return;
    // What the route's own classification answers over a cleared attempt is not
    // the clearing's answer.
    await this.observe(
      "clear",
      code === "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED" ? "ok" : code,
      {
        a,
        ...(options.faults ? { faults: options.faults } : {}),
        ...(options.moved === "clear" ? { during: "moved" } : {}),
      },
    );
  }

  async attach(
    options: Readonly<{
      /** Absent asks no workspace. */
      wanted?: string | null;
      scoped?: boolean;
      proof?: Readonly<Record<string, unknown>> | "none" | "unreadable";
      faults?: readonly Fault[] | undefined;
      /** What happens while the proof is read. */
      during?: "credential" | "workspace" | "challenge";
    }> = {},
  ): Promise<void> {
    this.arm({ faults: options.faults });
    const settings = this.settings();
    const connector = settings.connectors.secureMcp;
    const workspaceId = settings.computer.workspaces.length
      ? fixtureWorkspaceId
      : null;
    const proof = {
      challengeSha256: CHALLENGE,
      workspaceId,
      buildId: fixtureBuildId,
      connectorGeneration: String(connector.generation),
      receiptSha256: RECEIPT,
      ...(typeof options.proof === "object" ? options.proof : {}),
    };
    const scope = options.scoped
      ? {
          tunnelId: connector.tunnelId!,
          connectorGeneration: connector.generation,
          computerGeneration: settings.computer.generation,
          runtimeGeneration: RUNTIME,
          challengeSha256: CHALLENGE,
          buildId: fixtureBuildId,
          workspaceId,
          appName: APP,
        }
      : undefined;
    const core = {
      observeComputerConnectorVerification: async () => {
        this.events.push("proof");
        await this.meanwhile(async () => {
          if (options.during === "credential")
            await this.service.recordSecureMcpCredential("missing");
          if (options.during === "workspace")
            await this.service.updateComputerCommands("workspace");
          if (options.during === "challenge")
            await this.service.recordSecureMcpChallenge({
              challenge: "00000000-0000-4000-8000-000000000004",
              runtimeGeneration: RUNTIME,
              computerGeneration: 1,
              buildId: fixtureBuildId,
            });
        });
        if (options.proof === "unreadable") throw new Error("UNREADABLE");
        if (options.proof === "none") return { binding: {} };
        const binding = {
          buildId: proof.buildId,
          connectorGeneration: proof.connectorGeneration,
        };
        const receipt = {
          challengeSha256: proof.challengeSha256,
          binding,
          ...(proof.workspaceId === null
            ? {}
            : { workspaceId: proof.workspaceId }),
        };
        return {
          binding,
          ...(proof.workspaceId === null
            ? { catalogueReceipt: receipt }
            : { receipt }),
          receiptSha256: proof.receiptSha256,
        };
      },
    };
    const check = createConnectorCheck({
      configuration: () => this.service,
      secureMcpConnectorRuntime: () => this.runtime(),
      desktopGoCore: () => core,
      desktopAdmission: admission(),
      buildIdentity: { buildId: fixtureBuildId },
      connectorVerificationProof,
      configurationFailure: (code: string) => this.failure(code),
    } as any);
    const result = await check.checkSecureMcpAttachment(options.wanted, scope);
    this.disarm();
    await this.observe("attach", result.ok ? "ok" : result.error, {
      a: {
        ...(options.wanted === undefined ? {} : { wanted: options.wanted }),
        ...(scope ? { scope } : {}),
        ...(options.proof === "none" || options.proof === "unreadable"
          ? { proof: options.proof }
          : { proof }),
        ...(result.ok && result.evidence ? { evidence: result.evidence } : {}),
      },
      ...(options.faults ? { faults: options.faults } : {}),
      ...(options.during ? { during: options.during } : {}),
    });
  }
}

function admission(): DesktopAdmission {
  return new DesktopAdmission({
    chatGptReadonlyTask: () => false,
    directChatStart: () => false,
    chatGptAttachmentTask: () => false,
    workspaceEdit: () => false,
    codexAgent: () => false,
    hostCheck: () => false,
    connectorStart: () => false,
  });
}

const save = (on: string): Fault => ({ on, kind: "save" });
const readback = (on: string): Fault => ({ on, kind: "readback" });

const scripts: ReadonlyArray<
  readonly [string, Setup, (d: Desktop) => Promise<void>]
> = [];
const script = (
  name: string,
  setup: Setup,
  run: (d: Desktop) => Promise<void>,
) => (scripts as [string, Setup, typeof run][]).push([name, setup, run]);

const stored: Setup = { document: "ready", key: KEY };
const change = { tunnelId: TUNNEL, key: NEXT_KEY };
const kept = { tunnelId: TUNNEL, key: null };

// ---- the key ----

script("the key is kept and the tunnel changes", stored, async (d) => {
  await d.configure({ tunnelId: "tunnel_other", key: null });
  await d.configure({ tunnelId: "tunnel_other", key: null });
});
script("the key is kept but its file is gone", { document: "ready" }, (d) =>
  d.configure(kept),
);
script("the tunnel is saved and the key record is not", stored, (d) =>
  d.configure(
    { tunnelId: "tunnel_other", key: null },
    { faults: [save("credential")] },
  ),
);
script("the tunnel cannot be saved", stored, (d) =>
  d.configure(
    { tunnelId: "tunnel_other", key: null },
    { faults: [save("tunnel")] },
  ),
);
script("a new key replaces the old one", stored, (d) => d.configure(change));
script("the first key", { document: "ready" }, (d) => d.configure(change));
script("a running connector", { ...stored, running: true }, (d) =>
  d.configure(change),
);
script("an unresolved process", { ...stored, unresolved: true }, (d) =>
  d.configure(change),
);
script("an unknown runtime", { document: "unknown", key: KEY }, async (d) => {
  await d.configure(change);
  await d.configure(kept);
});
script("a pending app check", { document: "pending", key: KEY }, (d) =>
  d.configure(change),
);
script(
  "the begin step is refused by its rule",
  { document: "marked", key: KEY },
  (d) => d.configure(change),
);
script("the begin step is not written", stored, (d) =>
  d.configure(change, { faults: [save("begin")] }),
);
script("the begin step is not read back", stored, async (d) => {
  await d.configure(change, { faults: [readback("begin")] });
  await d.configure(change);
});
script("the begin step is not read back nor released", stored, async (d) => {
  await d.configure(change, {
    faults: [readback("begin"), save("release")],
  });
  await d.configure(change);
});
script("the key is not replaced", stored, async (d) => {
  await d.configure(change, { during: "key-kept" });
  await d.configure(change);
});
script("the key is not replaced and the release fails", stored, async (d) => {
  await d.configure(change, {
    during: "key-kept",
    faults: [save("release")],
  });
  await d.configure(change, { faults: [save("release")] });
  await d.configure(change);
});
script("the key replacement is unknown", stored, async (d) => {
  await d.configure(change, { during: "key-unknown" });
  await d.configure(change);
  await d.configure(kept);
  await d.restart();
  await d.configure(change);
});
script(
  "the settlement fails and the same key settles it",
  stored,
  async (d) => {
    await d.configure(change, { faults: [save("complete")] });
    await d.configure({ tunnelId: TUNNEL, key: OTHER_KEY });
    await d.configure({ tunnelId: "tunnel_other", key: NEXT_KEY });
    await d.configure(kept);
    await d.configure(change);
  },
);
script("the retried settlement fails again", stored, async (d) => {
  await d.configure(change, { faults: [save("complete")] });
  await d.configure(change, { faults: [save("complete")] });
  await d.configure(change);
});
script("another write moves a retained settlement", stored, async (d) => {
  await d.configure(change, { faults: [save("complete")] });
  await d.write();
  await d.configure(change);
});
script("a restart forgets a retained settlement", stored, async (d) => {
  await d.configure(change, { faults: [save("complete")] });
  await d.restart();
  await d.configure(change);
});
script("another change lands before the settlement", stored, async (d) => {
  await d.configure(change, { during: "another-change" });
  await d.configure(change);
});
script("the file moves on before the settlement", stored, async (d) => {
  await d.configure(change, { during: "file-moved" });
  await d.configure(change);
});
script("the settlement is not read back", stored, (d) =>
  d.configure(change, { faults: [readback("complete")] }),
);
script("save and connect names no recovery", stored, async (d) => {
  await d.setupSave({ tunnelId: TUNNEL, key: NEXT_KEY });
  await d.configure(
    { tunnelId: TUNNEL, key: OTHER_KEY },
    { faults: [save("complete")] },
  );
  await d.setupSave({ tunnelId: TUNNEL, key: OTHER_KEY });
});
script("save and connect names a stale recovery", stored, async (d) => {
  await d.configure(change, { faults: [save("complete")] });
  const held = d.steps.at(-1)!.v as {
    generation: number;
    revision: number;
    tunnelId: string;
  };
  await d.setupSave({
    tunnelId: TUNNEL,
    key: NEXT_KEY,
    recovery: { ...held, revision: held.revision + 1 },
  });
  await d.setupSave({ tunnelId: TUNNEL, key: NEXT_KEY, recovery: held });
  await d.setupSave({ tunnelId: TUNNEL, key: NEXT_KEY, recovery: held });
});

// ---- the claim and its clearing ----

const asking: Setup = { document: "challenge", running: true };

script("a claim is granted and stays", asking, async (d) => {
  await d.verify({ route: "sent" });
  await d.verify({ route: "sent" });
});
script("a claim over no folder", { document: "bare", running: true }, (d) =>
  d.verify({ route: "sent" }),
);
script("a claimed check stops before sending", asking, async (d) => {
  await d.verify({ route: "stopped" });
});
script("a challenge already claimed", { ...asking, claim: CHALLENGE }, (d) =>
  d.verify({ route: "sent" }),
);
script("a claim folder that is open", { ...asking, openClaims: true }, (d) =>
  d.verify({ route: "sent" }),
);
script("the pending record is not written", asking, (d) =>
  d.verify({ route: "stopped", faults: [save("pending")] }),
);
script("the pending mark cannot be cleared", asking, (d) =>
  d.verify({ route: "stopped", faults: [save("clear")] }),
);
script("the document moves before the claim", asking, (d) =>
  d.verify({ route: "sent", moved: "claim" }),
);
script("the document moves before the clearing", asking, (d) =>
  d.verify({ route: "stopped", moved: "clear" }),
);
script(
  "a claim beside an unsettled check",
  { document: "pending", running: true },
  (d) => d.verify({ route: "sent" }),
);
script(
  "a separate claim keeps the earlier mark",
  { document: "pending", running: true },
  (d) => d.verify({ route: "stopped", separate: true }),
);

// ---- the attachment ----

script("a proof is attached once", asking, async (d) => {
  await d.attach({ wanted: fixtureWorkspaceId, scoped: true });
  await d.attach({ wanted: fixtureWorkspaceId, scoped: true });
  await d.attach();
  await d.attach({ wanted: null });
});
script("a catalogue proof", { document: "bare", running: true }, (d) =>
  d.attach({ wanted: null }),
);
script(
  "a check of a pending attempt",
  { document: "pending", running: true },
  (d) => d.attach(),
);
script("no runtime to attach to", { document: "challenge" }, (d) => d.attach());
script(
  "no challenge to attach to",
  { document: "unknown", running: true },
  (d) => d.attach(),
);
script("a workspace that is not selected", asking, (d) =>
  d.attach({ wanted: null }),
);
script("no proof", asking, (d) => d.attach({ proof: "none" }));
script("an unreadable proof", asking, (d) => d.attach({ proof: "unreadable" }));
script("a proof of another check", asking, async (d) => {
  await d.attach({ proof: { challengeSha256: "e".repeat(64) } });
  await d.attach({ proof: { buildId: "e".repeat(64) } });
  await d.attach({ proof: { connectorGeneration: "9" } });
  await d.attach({ proof: { workspaceId: null } });
  await d.attach({ proof: { receiptSha256: "" } });
});
script("the connector changes while the proof is read", asking, (d) =>
  d.attach({ during: "credential" }),
);
script("the computer changes while the proof is read", asking, (d) =>
  d.attach({ during: "workspace" }),
);
script("the challenge changes while the proof is read", asking, (d) =>
  d.attach({ during: "challenge" }),
);
script("the attachment is not written", asking, (d) =>
  d.attach({ faults: [save("attach")] }),
);
script("the attachment is not read back", asking, (d) =>
  d.attach({ faults: [readback("attach")] }),
);

describe("connector credential and verification golden rows", () => {
  it("records every path of the desktop", { timeout: 300_000 }, async () => {
    const cases: Case[] = Object.entries(documents).map(([name, text]) => ({
      name: `document:${name}`,
      text,
      steps: [],
    }));
    for (const [name, setup, run] of scripts) {
      const desktop = await Desktop.open(setup);
      await run(desktop);
      running = undefined;
      await desktop.close();
      cases.push({ name, setup, steps: desktop.steps });
    }
    expectGoldenTable(
      "connector-credential-cases",
      "farol.connector-credential-cases.v1",
      cases,
    );
  });
});
