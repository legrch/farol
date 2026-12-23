// The start of the connector and the recovery of a lost transport as the desktop
// runs them today, recorded as golden rows that Go replays
// (`tests/integration/start`): every command must answer the same code, send and
// record in the same order and leave the same settings bytes. The real start,
// stop, recovery, executable verification, settings service (with Go's rules)
// and settings store run over temporary folders. The tunnel client, the Go
// backend, the lifecycle, the key file and the receipt are scripted, so no
// process, account or network is involved.
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll, describe, it, vi } from "vitest";

import { ConnectorHostError } from "../../apps/desktop/bridge/connector-host";
import { BridgeError } from "../../apps/desktop/bridge/client";
import { ProductSettingsStore } from "../../apps/desktop/configuration/product";
import { ConnectorRuntimeEffectUnknown } from "../../apps/desktop/connector/remote";
import { createConnectorStart } from "../../apps/desktop/connector/start";
import { createConnectorStop } from "../../apps/desktop/connector/stop";
import { connectorTransport } from "../../apps/desktop/connector/supervisor";
import { DesktopAdmission } from "../../apps/desktop/host/admission";
import { createExecutableHost } from "../../apps/desktop/host/executable";
import { AuthorityTransitionReservation } from "../../apps/desktop/host/transition";
import { TUNNEL_CLIENT } from "../../apps/desktop/tunnel-client-contract";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../../src/pkg/product-settings/contract";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../fixtures/guided-onboarding";
import { expectGoldenTable } from "../support/golden";
import { SettingsFaults } from "../support/recorders";
import { RuledConfigurationService } from "../support/rules";

const NOW = "2026-10-04T09:00:00.000Z";
const DIRECTORY = "/controlled/app";
const SHIPPED = `${DIRECTORY}/${TUNNEL_CLIENT.entry}`;
const LAUNCH_FILE = "/controlled/launch/computer-go-launch.json";
const LAUNCH_SHA = "a".repeat(64);
const STARTED = "f".repeat(64);
const APP = "Fixture app";

const sha = (bytes: string | Buffer) =>
  createHash("sha256").update(bytes).digest("hex").slice(0, 16);
const id = (n: number) =>
  `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;

// ---- starting documents ----

function document(change: (settings: any) => void = () => {}): string {
  const settings = guidedSettingsFixture() as any;
  const connector = settings.connectors.secureMcp;
  connector.tunnelClient.executablePath = SHIPPED;
  connector.tunnelClient.executableSha256 = TUNNEL_CLIENT.sha256;
  change(settings);
  return `${JSON.stringify(settings, null, 2)}\n`;
}

/** A connector that was stopped: no runtime, no proof. */
function stopped(settings: any): void {
  const connector = settings.connectors.secureMcp;
  connector.runtime = null;
  connector.attachment = null;
  settings.setup.connect = {
    ...settings.setup.connect,
    reachable: "unknown",
    verified: null,
  };
}

const chosen = (generation: number) => ({
  name: APP,
  tunnelId: "tunnel_ui_fixture",
  connectorGeneration: generation,
});

const documents = {
  stopped: document(stopped),
  ready: document((s) => {
    s.connectors.secureMcp.chatgptApp = chosen(1);
  }),
  drained: document((s) => {
    stopped(s);
    s.connectors.secureMcp.runtime = {
      state: "unreachable",
      connectorGeneration: 1,
      runtimeGeneration: "b".repeat(64),
      computerGeneration: 1,
      buildId: fixtureBuildId,
      observedAt: NOW,
    };
    s.setup.connect.unavailable = "CONNECTOR_UPDATE_DRAINED";
  }),
  // A choice of an earlier generation, which a ready start carries forward.
  restarted: document((s) => {
    stopped(s);
    s.connectors.secureMcp.generation = 2;
    s.connectors.secureMcp.chatgptApp = chosen(1);
  }),
  unshipped: document((s) => {
    stopped(s);
    const client = s.connectors.secureMcp.tunnelClient;
    client.executablePath = "/tmp/farol-onboarding-fixture/tunnel-client";
    client.executableSha256 = "e".repeat(64);
  }),
  tunnelless: document((s) => {
    stopped(s);
    s.connectors.secureMcp.tunnelId = null;
  }),
  keyless: document((s) => {
    stopped(s);
    s.connectors.secureMcp.credential = "missing";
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
} as const;

// ---- one scripted desktop ----

type Setup = Readonly<{
  document: keyof typeof documents;
  running?: boolean;
  unresolved?: boolean;
  unheld?: boolean;
  closed?: boolean;
  slotBusy?: boolean;
  reserved?: boolean;
  fresh?: boolean;
}>;
type Script = Readonly<{
  /** How a port answers, by the event that records its call. */
  ports?: Record<string, string>;
  /** What else happens while that call is under way. */
  during?: Record<string, string>;
  /** The record that fails, and how. */
  fail?: Record<string, "save" | "readback">;
  /** The call after whose effect the process dies. */
  crash?: string;
}>;
type Command = Readonly<{
  op: "start" | "repair" | "resume" | "held" | "recover";
}>;
type Case = Script &
  Command & {
    name: string;
    setup?: Setup;
    text?: string;
    /** The answer: "ok" or the code. */
    r?: string;
    e?: string[];
    /** Digest of config.json after the command. */
    d?: string;
    /** The open the answer names. */
    a?: unknown;
    /** The runtime a successful start answers with. */
    v?: string;
    /** What the start of the next process answers after a crash. */
    next?: Readonly<{ r: string; d: string }>;
  };

const roots: string[] = [];
beforeAll(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date(NOW));
  vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterAll(async () => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

const records: Record<string, string> = {
  recordSecureMcpStopped: "stopped",
  recordSecureMcpRuntime: "runtime",
  recordSecureMcpChallenge: "challenge",
  selectSecureMcpChatGptApp: "app",
  recordSecureMcpTunnelClient: "client",
};

type Binding = Record<
  | "buildId"
  | "profileId"
  | "backendGeneration"
  | "runtimeId"
  | "connectorGeneration",
  string
>;

class Desktop {
  readonly events: string[] = [];
  private service!: RuledConfigurationService;
  private faults!: SettingsFaults;
  private closed: boolean;
  private isRunning: boolean;
  private binding: Binding | undefined;
  private closure: unknown;
  private observing = true;
  private resumable = true;
  private ids = 0;
  private lifecycleStops = 0;
  private cancellation: AbortController | null = null;
  private inFlight: Promise<void> | null = null;
  private die!: () => void;
  readonly died = new Promise<void>((resolve) => (this.die = resolve));

  private constructor(
    readonly root: string,
    readonly setup: Setup,
    readonly script: Script,
    generation: number,
  ) {
    this.closed = setup.closed === true;
    this.isRunning = setup.running === true;
    this.binding = {
      buildId: fixtureBuildId,
      profileId: "profile",
      backendGeneration: "backend",
      runtimeId: id(999),
      connectorGeneration: String(generation),
    };
  }

  /** Ends the core: one serves a state directory at a time. */
  async end(): Promise<void> {
    await this.service.stopCore();
  }

  /** The next process over the folder a dead one left. */
  async restart(): Promise<Desktop> {
    await this.end();
    const text = await fs.readFile(path.join(this.root, "config.json"), "utf8");
    const next = new Desktop(
      this.root,
      { document: this.setup.document },
      {},
      JSON.parse(text).connectors.secureMcp.generation,
    );
    // Nothing of the dead process is there: no session and no tunnel.
    next.binding = undefined;
    await next.compose();
    return next;
  }

  static async open(setup: Setup, script: Script): Promise<Desktop> {
    const root = await fs.realpath(
      await fs.mkdtemp(path.join(os.tmpdir(), "farol-start-")),
    );
    roots.push(root);
    const text = documents[setup.document];
    await fs.writeFile(path.join(root, "config.json"), text, { mode: 0o600 });
    const desktop = new Desktop(
      root,
      setup,
      script,
      JSON.parse(text).connectors.secureMcp.generation,
    );
    await desktop.compose();
    return desktop;
  }

  private async compose(): Promise<void> {
    const store = new ProductSettingsStore({ root: this.root });
    this.faults = new SettingsFaults(path.join(this.root, "config.json"));
    this.service = new RuledConfigurationService(store, { now: () => NOW });
    this.service.around = this.faults.around;
    for (const [method, event] of Object.entries(records)) {
      const target = this.service as unknown as Record<
        string,
        (...args: any[]) => Promise<unknown>
      >;
      const original = target[method]!.bind(this.service);
      target[method] = (...args: any[]) => {
        const detail =
          event === "stopped" && args[0]
            ? `:${args[0]}`
            : event === "runtime"
              ? `:${args[0].state}`
              : "";
        return this.recorded(event, detail, () => original(...args));
      };
    }
    // The desktop asks Go's key owner whether a key is saved. The row's key
    // file is scripted here, with the record Go makes of an absent one.
    this.service.custody = async () => {
      const how = await this.port("key");
      if (how === "missing")
        await this.recorded("credential", "", () =>
          this.service.connectorRecord("recordCredential", {
            credential: "missing",
          }),
        );
      const result = { ok: true as const, snapshot: this.service.snapshot() };
      return {
        result,
        answer: !how
          ? { status: "done" as const, stored: true }
          : how === "missing"
            ? { status: "done" as const, stored: false }
            : {
                status: "refused" as const,
                code: "CONNECTOR_CREDENTIAL_STORE_FAILED",
              },
      };
    };
    await this.service.initialize();
  }

  /** One change of the settings, recorded with what was scripted for it. */
  private async recorded<Result>(
    event: string,
    detail: string,
    change: () => Promise<Result>,
  ): Promise<Result> {
    this.events.push(`${event}${detail}`);
    const fault = this.script.fail?.[event];
    if (fault === "save") this.faults.save = true;
    if (fault === "readback") this.faults.readback = true;
    const result = await change();
    await this.meanwhile(event);
    return result;
  }

  /** One call of a port: it is recorded, things happen, and it is answered. */
  private async port(event: string, detail = ""): Promise<string | undefined> {
    this.events.push(detail ? `${event}:${detail}` : event);
    await this.meanwhile(event);
    return this.script.ports?.[event];
  }

  private async meanwhile(event: string): Promise<void> {
    if (this.script.crash === event) {
      this.die();
      await new Promise(() => {});
    }
    switch (this.script.during?.[event]) {
      case "cancel":
        this.cancellation?.abort();
        break;
      case "close":
        this.closed = true;
        break;
      case "sleep":
        this.observing = false;
        break;
      case "sleep-forever":
        this.observing = this.resumable = false;
        break;
      case "edit": {
        const result = await this.service.updateGeneral({
          openAtLaunch: "home",
          sidebarDefault: "full",
          activityDetail: "technical",
        });
        if (!result.ok) throw new Error(result.error);
      }
    }
  }

  private failure(
    error: string,
    connectorAttempt?: unknown,
  ): ProductConfigurationResult {
    return ProductConfigurationResultSchema.parse({
      ok: false,
      error,
      snapshot: this.service.snapshot(),
      ...(connectorAttempt ? { connectorAttempt } : {}),
    });
  }

  private async unlessFailed(event: string): Promise<void> {
    if ((await this.port(event)) === "fail")
      throw new Error("SYNTHETIC_PORT_FAILURE");
  }

  private runtime() {
    return {
      hasUnresolvedEffect: () => this.setup.unresolved === true,
      isRunning: () => this.isRunning,
      observeStopAttempt: (work: () => Promise<unknown>) => work(),
      stop: async () => {
        await this.unlessFailed("tunnel-stop");
        this.isRunning = false;
      },
      configure: async (input: any) => {
        const how = await this.port("configure");
        if (how === "unknown") throw new ConnectorRuntimeEffectUnknown();
        if (how === "refused") throw new Error("CONNECTOR_PROFILE_FAILED");
        input.beforeEffect();
      },
      doctor: async () => this.unlessFailed("doctor"),
      start: async (input: any) => {
        const how = await this.port(
          "start",
          `${input.connectorGeneration}/${input.computerGeneration}`,
        );
        if (how === "refused") throw new Error("CONNECTOR_START_FAILED");
        const state =
          how === "unreachable"
            ? "unreachable"
            : how === "unknown"
              ? "outcome_unknown"
              : "ready";
        this.isRunning = state !== "unreachable";
        // As the desktop's runtime does while it waits: a withdrawn start
        // throws here and Go still finishes it.
        input.beforeEffect();
        return { state, runtimeGeneration: STARTED };
      },
    };
  }

  private core() {
    return {
      independentSession: this.setup.fresh === true,
      observeOriginalStop: async () => {
        const how = await this.port("original-stop");
        if (how === "unreadable") throw new Error("SYNTHETIC_UNREADABLE");
        return { restricted: how === "restricted" };
      },
      currentComputerConnectorBinding: () => this.binding,
      computerConnectorClosureReceipt: () => this.closure,
      closeComputerConnector: async () => {
        const how = await this.port("close-session");
        if (how === "fail") throw new Error("SYNTHETIC_PORT_FAILURE");
        this.closure =
          how === "nothing" || !this.binding
            ? undefined
            : {
                result: {
                  closed: true,
                  binding:
                    how === "crossed"
                      ? { ...this.binding, backendGeneration: "other" }
                      : this.binding,
                  recovery: this.script.ports?.["recovery"] ?? "settled",
                },
              };
        this.binding = undefined;
      },
      openComputerConnector: async (
        runtimeId: string,
        intent: string,
        challenge: string,
        _root: string,
        from?: Binding,
      ) => {
        const how = await this.port(
          "open",
          `${intent.slice(0, 16)}/${challenge.slice(0, 16)}${from ? "/from" : ""}`,
        );
        const host = (code: string, outcome: "known" | "unknown") =>
          new ConnectorHostError(
            outcome === "known" ? "refused" : "unknown",
            code,
            "computer.connector.open",
            id(++this.ids),
            id(++this.ids),
            outcome,
          );
        if (how === "refused")
          throw host("connector_open_refused_before_publication", "known");
        if (how === "lost") throw host("connector_open_unconfirmed", "unknown");
        if (how === "plain")
          throw new BridgeError("refused", "SYNTHETIC_FAILURE");
        if (how) throw new Error(how);
        this.binding = {
          buildId: fixtureBuildId,
          profileId: "profile",
          backendGeneration: "successor",
          runtimeId,
          connectorGeneration: "1",
        };
        return { launchFile: LAUNCH_FILE, launchSha256: LAUNCH_SHA };
      },
    };
  }

  private parts() {
    const self = this;
    const runtime = this.runtime();
    const core = this.core();
    const admission = new DesktopAdmission({
      chatGptReadonlyTask: () => false,
      directChatStart: () => false,
      chatGptAttachmentTask: () => false,
      workspaceEdit: () => false,
      codexAgent: () => false,
      hostCheck: () => false,
      connectorStart: () => false,
    });
    const transitions = new AuthorityTransitionReservation();
    const operations = { record: () => {}, begin: () => () => {} } as any;
    const lifecycle = {
      prepare: async () => {
        const how = await this.port("prepare");
        if (how === "stopped")
          throw new Error("COMPUTER_MCP_PREPARATION_STOPPED");
        if (how) throw new Error("SYNTHETIC_PORT_FAILURE");
      },
      beginStop: async () => {
        this.lifecycleStops++;
        await this.unlessFailed("begin-stop");
      },
      waitForStop: () => this.unlessFailed("wait-stop"),
      confirmStop: () => this.unlessFailed("confirm-stop"),
      hasUnconfirmedStop: async () =>
        (await this.port("unconfirmed")) === "pending",
    };
    const stop = createConnectorStop({
      secureMcpConnectorRuntime: () => runtime as any,
      desktopGoCore: () => core as any,
      saved: { get: () => null, set: () => {} },
      operationsStore: () => operations,
      statePaths: () => ({ secureMcpLaunch: "/controlled/launch" }),
      createLifecycle: () => lifecycle,
    });
    const executable = createExecutableHost({
      configuration: () => self.service,
      secureMcpConnectorRuntime: () => runtime,
      directory: DIRECTORY,
      configurationFailure: (code: any) => self.failure(code),
      probeTunnelClient: async () => {
        const how = await this.port("probe");
        if (how === "then-running") this.isRunning = true;
        else if (how) throw new Error(how);
        return {
          executablePath: SHIPPED,
          executableSha256: TUNNEL_CLIENT.sha256,
          version: "1.2.3",
          protocol: "openai-tunnel-client/v1",
        };
      },
      env: {},
    } as any);
    const supervisor = () => transport;
    const start = createConnectorStart({
      configuration: () => self.service,
      secureMcpConnectorRuntime: () => runtime,
      desktopGoCore: () => core,
      summaryFenceRecovery: () =>
        this.setup.unheld
          ? {
              status: "kept",
              code: "EXECUTION_FENCE_UNRECONCILED",
              held: false,
            }
          : { status: "reconciled" },
      connectorStartCancellation: () => this.cancellation,
      setConnectorStartCancellation: (value: AbortController | null) => {
        this.cancellation = value;
      },
      setConnectorStartInFlight: (value: Promise<void> | null) => {
        this.inFlight = value;
      },
      desktopAdmission: {
        occupied: (kind: any) => admission.occupied(kind),
        reserveAdmitted: (kind: any) => admission.reserveAdmitted(kind),
        closed: () => this.closed,
      },
      authorityTransitions: transitions,
      buildIdentity: { buildId: fixtureBuildId },
      randomUUID: () => id(++this.ids),
      directory: DIRECTORY,
      installedUpdates: {
        resources: () => ({
          directory: "/controlled/resources",
          executable: "/controlled/Farol",
          recheck: () => this.unlessFailed("resources"),
        }),
      },
      operationsStore: () => operations,
      statePaths: () => ({ secureMcpLaunch: "/controlled/launch" }),
      configurationFailure: (code: any, attempt?: any) =>
        self.failure(code, attempt),
      transitionRefusal: () => self.failure("AUTHORITY_CHANGE_IN_PROGRESS"),
      stopAndConfirmComputerMcp: stop.stopAndConfirmComputerMcp,
      computerMcpLifecycle: () => lifecycle,
      e2eTunnelClientExecutable: () => undefined,
      verifyTunnelClientExecutable: (executablePath: string) =>
        executable.verifyTunnelClientExecutable(executablePath),
      verifySelectedTunnelClient: async () => {
        const how = await this.port("verify");
        if (how) throw new Error(how);
      },
      clearConnectorVerificationReceipt: () =>
        this.unlessFailed("receipt-clear"),
      connectorAttemptGeneration: (input: any) =>
        supervisor().connectorAttemptGeneration(input),
    } as any);
    const transport = connectorTransport({
      configuration: () => self.service,
      secureMcpConnectorRuntime: () => runtime,
      desktopGoCore: () => core,
      quitInProgress: () => this.closed,
      installedUpdateAdmission: () => false,
      connectorTaskAdmission: () => admission.occupied("connector-task"),
      reserveConnectorTask: () => admission.reserveAdmitted("connector-task"),
      connectorStartInFlight: () => this.inFlight,
      configurationRequests: () => 0,
      summaryFenceRecovery: () => ({ status: "reconciled" }),
      codexAgentOperationActive: () => false,
      authorityTransitions: () => transitions,
      computerMcpLifecycle: () => lifecycle,
      stopAndConfirmComputerMcp: stop.stopAndConfirmComputerMcp,
      observeConnectorStart: start.observeConnectorStart,
      startAdmittedSecureMcpConnector: start.startAdmittedSecureMcpConnector,
      configurationFailure: (code: any) => self.failure(code),
      transitionRefusal: () => self.failure("AUTHORITY_CHANGE_IN_PROGRESS"),
      buildId: fixtureBuildId,
    } as any);
    return { start, transport, admission, transitions };
  }

  async run(op: Command["op"]): Promise<ProductConfigurationResult> {
    const { start, transport, admission, transitions } = this.parts();
    if (this.setup.slotBusy) admission.reserveAdmitted("connector-task");
    if (this.setup.reserved) transitions.tryReserve("authority-change");
    if (op === "recover") {
      const captured = transport.captureConnectorTransport();
      if (!captured) throw new Error("nothing was captured");
      return transport.recoverConnectorTransport(
        captured,
        () => this.observing,
        async () => (this.resumable ? () => true : null),
      );
    }
    if (op === "held") {
      const reservation = transitions.tryReserve("connector-start")!;
      const slot = admission.reserveAdmitted("connector-task");
      try {
        return await start.startAdmittedSecureMcpConnector(false);
      } finally {
        slot.release();
        reservation.release();
      }
    }
    return start.startSecureMcpConnector(op === "repair", op === "resume");
  }

  async digest(): Promise<string> {
    return sha(await fs.readFile(path.join(this.root, "config.json")));
  }
}

// ---- the cases ----

function cases(): Case[] {
  const list: Case[] = [];
  const add = (
    name: string,
    op: Command["op"],
    setup: Setup,
    script: Script = {},
  ) => list.push({ name, op, setup, ...script });
  const stoppedDocument: Setup = { document: "stopped" };
  const ready: Setup = { document: "ready", running: true };
  const idle: Setup = { document: "ready" };

  add("starts a stopped connector", "start", stoppedDocument);
  add("repairs a running connector", "repair", ready);
  add("repairs for a session that owns nothing", "repair", {
    document: "ready",
    fresh: true,
  });
  add("resumes the saved connection", "resume", idle);
  add("resumes what an update drained", "resume", { document: "drained" });
  add("starts what an update drained", "start", { document: "drained" });
  add("carries the chosen app", "start", { document: "restarted" });
  add("rebinds the shipped client", "start", { document: "unshipped" });
  add("starts inside a key change", "held", stoppedDocument);

  // Refusals before any effect.
  add("refuses a running connector", "start", ready);
  add("refuses beside another task", "start", {
    document: "stopped",
    slotBusy: true,
  });
  add("refuses beside another change", "start", {
    document: "stopped",
    reserved: true,
  });
  add("refuses after Quit", "start", { document: "stopped", closed: true });
  add("refuses under an original stop", "start", stoppedDocument, {
    ports: { "original-stop": "restricted" },
  });
  add("refuses over an unreadable stop", "start", stoppedDocument, {
    ports: { "original-stop": "unreadable" },
  });
  add("refuses over an unresolved effect", "start", {
    document: "stopped",
    unresolved: true,
  });
  add("refuses over an uncertain document", "start", {
    document: "uncertain",
  });
  add("refuses without the execution fence", "start", {
    document: "stopped",
    unheld: true,
  });
  add("refuses without a tunnel", "start", { document: "tunnelless" });
  add("refuses without a saved key", "start", { document: "keyless" });

  // Repair and the withdrawal of the live proof.
  add("cannot confirm the stop of a repair", "repair", ready, {
    ports: { "wait-stop": "fail" },
  });
  add("cannot begin the stop of a repair", "repair", ready, {
    ports: { "begin-stop": "fail" },
  });
  add("cannot record a repair's withdrawal", "repair", ready, {
    fail: { stopped: "save" },
  });
  add("cannot record a resume's withdrawal", "resume", idle, {
    fail: { stopped: "save" },
  });
  add("cannot read a resume's withdrawal back", "resume", idle, {
    fail: { stopped: "readback" },
  });

  // The executable and the key.
  for (const code of [
    "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE",
    "TUNNEL_CLIENT_SELECTION_INVALID",
    "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
    "TUNNEL_CLIENT_INCOMPATIBLE",
    "SYNTHETIC_PROBE_FAILURE",
  ])
    add(
      `keeps a probe's refusal ${code}`,
      "start",
      { document: "unshipped" },
      {
        ports: { probe: code },
      },
    );
  add(
    "does not rebind a client that runs",
    "start",
    { document: "unshipped" },
    {
      ports: { probe: "then-running" },
    },
  );
  add(
    "cannot record the rebound client",
    "start",
    { document: "unshipped" },
    {
      fail: { client: "save" },
    },
  );
  add("refuses an unsafe executable", "start", stoppedDocument, {
    ports: { verify: "TUNNEL_CLIENT_EXECUTABLE_UNSAFE" },
  });
  add("refuses a stale executable", "start", stoppedDocument, {
    ports: { verify: "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE" },
  });
  add("records an unsafe executable on resume", "resume", idle, {
    ports: { verify: "TUNNEL_CLIENT_EXECUTABLE_UNSAFE" },
  });
  add("notes a missing key", "start", stoppedDocument, {
    ports: { key: "missing" },
  });
  add("notes nothing over a failing key file", "start", stoppedDocument, {
    ports: { key: "fail" },
  });
  add("cannot note a missing key", "start", stoppedDocument, {
    ports: { key: "missing" },
    fail: { credential: "save" },
  });

  // The session.
  add("cannot clear the receipt", "start", stoppedDocument, {
    ports: { "receipt-clear": "fail" },
  });
  add("is refused an open", "start", stoppedDocument, {
    ports: { open: "refused" },
  });
  add("loses an open", "start", stoppedDocument, {
    ports: { open: "lost" },
  });
  add("cannot record a lost open", "start", stoppedDocument, {
    ports: { open: "lost" },
    fail: { runtime: "save" },
  });
  for (const code of [
    "COMPUTER_MCP_GO_LAUNCH_UNAVAILABLE",
    "SECURE_MCP_WORKSPACE_REQUIRED",
    "SECURE_MCP_WORKSPACE_LIMIT",
  ])
    add(`keeps an open's refusal ${code}`, "start", stoppedDocument, {
      ports: { open: code },
    });
  add("cannot prepare after a newer Stop", "start", stoppedDocument, {
    ports: { prepare: "stopped" },
  });
  add("cannot prepare", "start", stoppedDocument, {
    ports: { prepare: "fail" },
  });

  // The tunnel.
  const tunnel = (name: string, script: Script) =>
    add(name, "start", stoppedDocument, script);
  tunnel("finds another image", { ports: { resources: "fail" } });
  tunnel("is refused a configuration", { ports: { configure: "refused" } });
  tunnel("loses a configuration", { ports: { configure: "unknown" } });
  tunnel("cannot record a lost configuration", {
    ports: { configure: "unknown" },
    fail: { runtime: "save" },
  });
  tunnel("cannot record a refused configuration", {
    ports: { configure: "refused" },
    fail: { runtime: "save" },
  });
  tunnel("fails the doctor", { ports: { doctor: "fail" } });
  tunnel("cannot record a failed doctor", {
    ports: { doctor: "fail" },
    fail: { runtime: "save" },
  });
  tunnel("is refused a start", { ports: { start: "refused" } });
  tunnel("starts an unreachable client", {
    ports: { start: "unreachable" },
  });
  tunnel("loses a start", { ports: { start: "unknown" } });
  tunnel("cannot record a lost start", {
    ports: { start: "unknown" },
    fail: { runtime: "save" },
  });
  tunnel("cannot record the runtime", { fail: { runtime: "save" } });
  tunnel("cannot read the runtime back", { fail: { runtime: "readback" } });
  tunnel("cannot record the challenge", { fail: { challenge: "save" } });
  tunnel("cannot stop after a lost challenge", {
    fail: { challenge: "save" },
    ports: { "wait-stop": "fail" },
  });
  tunnel("records neither challenge nor stop", {
    fail: { challenge: "save", stopped: "save" },
  });
  add(
    "cannot record the carried app",
    "start",
    { document: "restarted" },
    { fail: { app: "save" } },
  );

  // A Quit or an owner's Stop arrives while a step is under way.
  for (const step of [
    "key",
    "receipt-clear",
    "open",
    "prepare",
    "resources",
    "configure",
    "doctor",
    "start",
    "runtime",
    "challenge",
  ]) {
    tunnel(`is quit during ${step}`, { during: { [step]: "close" } });
    tunnel(`is cancelled during ${step}`, { during: { [step]: "cancel" } });
  }
  tunnel("is cancelled during a start that is refused", {
    ports: { start: "refused" },
    during: { start: "cancel" },
  });

  // Recovery of a lost transport.
  const recover = (name: string, script: Script = {}) =>
    add(name, "recover", ready, script);
  recover("recovers a lost transport");
  recover("leaves a transport under an unconfirmed stop", {
    ports: { unconfirmed: "pending" },
  });
  recover("cannot confirm the recovery's stop", {
    ports: { "wait-stop": "fail" },
  });
  recover("is given another session's closure", {
    ports: { "close-session": "crossed" },
  });
  recover("closes nothing", { ports: { "close-session": "nothing" } });
  recover("finds changed settings after the stop", {
    during: { "close-session": "edit" },
  });
  recover("cannot record the recovery's stop", {
    fail: { stopped: "save" },
  });
  for (const disposition of [
    "pending_operation",
    "operation_unknown",
    "authority_unknown",
    "unavailable",
  ])
    recover(`stops at a closure that is ${disposition}`, {
      ports: { recovery: disposition },
    });
  recover("waits out a sleep", { during: { "close-session": "sleep" } });
  recover("is invalidated while asleep", {
    during: { "close-session": "sleep-forever" },
  });
  recover("is quit during the stop", {
    during: { "close-session": "close" },
  });
  recover("is quit after the recorded stop", {
    during: { stopped: "close" },
  });
  recover("recovers into an unsafe executable", {
    ports: { verify: "TUNNEL_CLIENT_EXECUTABLE_UNSAFE" },
  });
  recover("loses the recovery's open", { ports: { open: "lost" } });

  // The process dies after each step of a repair: the records it leaves are
  // ones the desktop's start reads.
  for (const step of [
    "original-stop",
    "begin-stop",
    "wait-stop",
    "tunnel-stop",
    "close-session",
    "confirm-stop",
    "stopped",
    "verify",
    "key",
    "receipt-clear",
    "open",
    "prepare",
    "resources",
    "configure",
    "doctor",
    "start",
    "runtime",
    "challenge",
  ])
    add(`dies after ${step}`, "repair", ready, { crash: step });
  return list;
}

describe("connector start cases", () => {
  it("records every path of the start and of the recovery", async () => {
    const rows: Case[] = Object.entries(documents).map(([name, text]) => ({
      name: `document ${name}`,
      op: "start",
      text,
    }));
    for (const script of cases()) {
      const desktop = await Desktop.open(script.setup!, script);
      if (script.crash) {
        await Promise.race([desktop.run(script.op), desktop.died]);
        const left = { e: [...desktop.events], d: await desktop.digest() };
        const second = await desktop.restart();
        const after = await second.run("start");
        rows.push({
          ...script,
          ...left,
          next: {
            r: after.ok ? "ok" : after.error,
            d: await second.digest(),
          },
        });
        await second.end();
        continue;
      }
      const result = await desktop.run(script.op);
      rows.push({
        ...script,
        r: result.ok ? "ok" : result.error,
        e: desktop.events,
        d: await desktop.digest(),
        ...(!result.ok && result.connectorAttempt
          ? { a: result.connectorAttempt }
          : {}),
        ...(result.ok && result.evidence?.kind === "connector.runtime"
          ? { v: result.evidence.runtimeGeneration }
          : {}),
      });
      await desktop.end();
    }
    expectGoldenTable("connector-start-cases", "connector-start-cases/1", rows);
  }, 180_000);
});
