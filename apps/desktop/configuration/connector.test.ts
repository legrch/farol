import { createHash, randomUUID } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ProductSettingsStore } from "./product";
import {
  buildEngine,
  RuledConfigurationService as ProductConfigurationService,
} from "../../../tests/support/rules";
import type { CustodyReply } from "../bridge/settings";
import { mappedOperationOutcome } from "../renderer/operation-outcomes";
import { fixtureTaskModelPolicy } from "../../../tests/fixtures/task-policy";
import { admissionFixture } from "../../../tests/support/desktop-admission";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../../../tests/fixtures/guided-onboarding";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
  type ProductConfigurationSnapshot,
} from "../../../src/pkg/product-settings/contract";
import {
  createConfigurationConnector,
  type ConfigurationConnectorPorts,
} from "./connector";
import { ConnectorHostBridge } from "../bridge/connector-host";
import { ConnectionBridge } from "../bridge/connection";
import { createConnectorCommands } from "../connector/command";
import { commandAllowed } from "../../../src/ui/renderer/command-eligibility";
import type { WindowSnapshot } from "../../../src/ui/renderer/contract";
import { initial } from "../renderer/snapshot";

// These scripted ports cover command routing only. They do not qualify native
// startup, credentials, filesystem Stop, a live provider or a production profile.
function fixture() {
  const snapshot = { status: "error", error: "SETTINGS_READ_FAILED" } as const;
  const result = ProductConfigurationResultSchema.parse({ ok: true, snapshot });
  const start = vi.fn(async () => result);
  const stop = vi.fn(async () => result);
  const verifyClient = vi.fn(async () => result);
  const selected = vi.fn(async () => "cancelled");
  const boundary = {
    configuration: () => ({ snapshot: () => snapshot }),
    configurationFailure: (error: string) =>
      ProductConfigurationResultSchema.parse({ ok: false, error, snapshot }),
    connectorCommands: () => ({ start, stop }),
    selectedTunnelClientExecutable: selected,
    verifyTunnelClientExecutable: verifyClient,
  };
  // One test-only cast admits partial owners. Each test may call only the
  // explicitly scripted ports; a missing port fails rather than hiding effects.
  const handler = createConfigurationConnector(
    boundary as unknown as ConfigurationConnectorPorts,
  );
  return { handler, result, start, stop, verifyClient, selected };
}

describe("connector configuration command routing", () => {
  it.each([
    ["connector.start", false],
    ["connector.repair", true],
  ] as const)("asks %s of the one commands owner", async (kind, repair) => {
    const f = fixture();
    expect(await f.handler.configureAdmittedConnector({ kind })).toBe(f.result);
    expect(f.start).toHaveBeenCalledExactlyOnceWith(repair);
    expect(f.verifyClient).not.toHaveBeenCalled();
  });

  it("asks connector.stop of the one commands owner", async () => {
    const f = fixture();
    expect(
      await f.handler.configureAdmittedConnector({ kind: "connector.stop" }),
    ).toBe(f.result);
    expect(f.stop).toHaveBeenCalledOnce();
    expect(f.start).not.toHaveBeenCalled();
  });

  it("refuses retained save-and-connect without entering the ordinary start path", async () => {
    const f = fixture();
    expect(
      await f.handler.configureAdmittedConnector({
        kind: "connector.save-and-connect",
        operationId: "11111111-1111-4111-8111-111111111111",
        buildId: "a".repeat(64),
        tunnelId: "fixture",
        runtimeKey: "fixture-runtime-key-000000000000",
      }),
    ).toMatchObject({ ok: false, error: "AUTHORITY_CHANGE_IN_PROGRESS" });
    expect(f.start).not.toHaveBeenCalled();
    expect(f.selected).not.toHaveBeenCalled();
  });

  it("stops cancelled selection before any verification effect", async () => {
    const f = fixture();
    expect(
      await f.handler.configureAdmittedConnector({
        kind: "connector.select-client",
      }),
    ).toMatchObject({ ok: false, error: "TUNNEL_CLIENT_PICKER_CANCELLED" });
    expect(f.selected).toHaveBeenCalledOnce();
    expect(f.verifyClient).not.toHaveBeenCalled();
  });
});

// Go is asked for the hold only once the window's own lane is taken, and the
// answer may never come.
describe("a check whose hold is lost", () => {
  it.each([
    {
      kind: "connector.select-chatgpt-app",
      name: "Farol",
      tunnelId: "tunnel",
      connectorGeneration: 1,
    },
    { kind: "connector.check-health" },
  ] as const)("$kind keeps nothing reserved", async (command) => {
    const { desktopAdmission } = admissionFixture({});
    const hold = vi.fn(async (): Promise<never> => {
      expect(desktopAdmission.occupied("connector-task")).toBe(true);
      throw new Error("lost");
    });
    const handler = createConfigurationConnector({
      desktopAdmission,
      authority: { hold },
      configuration: () => ({}),
      secureMcpConnectorRuntime: () => ({}),
      desktopGoCore: () => null,
    } as unknown as ConfigurationConnectorPorts);
    await expect(handler.configureAdmittedConnector(command)).rejects.toThrow(
      "lost",
    );
    expect(hold).toHaveBeenCalledOnce();
    expect(desktopAdmission.occupied("connector-task")).toBe(false);
  });
});

function setupFixture() {
  const settings = guidedSettingsFixture();
  const snapshot = { status: "ready", settings } as const;
  const command = {
    kind: "connector.save-and-connect",
    operationId: "11111111-1111-4111-8111-111111111111",
    buildId: fixtureBuildId,
    tunnelId: settings.connectors.secureMcp.tunnelId!,
    runtimeKey: "fixture-runtime-key-000000000000",
  } as const;
  const desktopAdmission = admissionFixture({}).desktopAdmission;
  const result = ProductConfigurationResultSchema.parse({ ok: true, snapshot });
  const saveAndConnect = vi.fn(
    async (
      _command: unknown,
      recovered: (recovery: null) => void,
    ): Promise<ProductConfigurationResult> => {
      expect(desktopAdmission.configurationRequests).toBe(1);
      recovered(null);
      return result;
    },
  );
  const setupRefusal = vi.fn((_identity: unknown, error: string) =>
    ProductConfigurationResultSchema.parse({ ok: false, error, snapshot }),
  );
  const delivered = vi.fn(
    (_kind: string, value: ProductConfigurationResult) => value,
  );
  const boundary = {
    desktopAdmission,
    configuration: () => ({ snapshot: () => snapshot }),
    buildIdentity: () => ({ buildId: fixtureBuildId }),
    connectorCommands: () => ({ saveAndConnect, setupRefusal }),
    deliverConfigurationReply: delivered,
  };
  // Identity-bearing owner objects are partial scripted doubles at this one
  // test-only boundary.
  const handler = createConfigurationConnector(
    boundary as unknown as ConfigurationConnectorPorts,
  );
  return {
    command,
    handler,
    desktopAdmission,
    result,
    saveAndConnect,
    setupRefusal,
    delivered,
  };
}

describe("connector Setup composition", () => {
  it("asks one command while it holds the configuration request", async () => {
    const f = setupFixture();
    expect(await f.handler.configureSaveAndConnect(f.command)).toBe(f.result);
    expect(f.saveAndConnect).toHaveBeenCalledOnce();
    expect(f.delivered).toHaveBeenCalledExactlyOnceWith(
      "connector.save-and-connect",
      f.result,
    );
    expect(f.desktopAdmission.configurationRequests).toBe(0);
  });

  it("asks nothing for what another build's window entered", async () => {
    const f = setupFixture();
    expect(
      await f.handler.configureSaveAndConnect({
        ...f.command,
        buildId: "b".repeat(64),
      }),
    ).toMatchObject({ ok: false, error: "CONNECTOR_SETUP_BINDING_CHANGED" });
    expect(f.saveAndConnect).not.toHaveBeenCalled();
    expect(f.desktopAdmission.configurationRequests).toBe(0);
  });

  it("frees the request when the command throws", async () => {
    const f = setupFixture();
    f.saveAndConnect.mockRejectedValueOnce(new Error("lost"));
    await expect(f.handler.configureSaveAndConnect(f.command)).rejects.toThrow(
      "lost",
    );
    expect(f.desktopAdmission.configurationRequests).toBe(0);
  });
});

// Real Settings service over the real core, which holds the key. Invented keys;
// no installed profile, keychain or live connector is touched.

const NEW_KEY = "fixture-runtime-key-marker-0000000000";
const roots: string[] = [];
const services: ProductConfigurationService[] = [];

afterEach(async () => {
  vi.restoreAllMocks();
  for (const service of services.splice(0)) await service.stopCore();
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

// `recovered` stands the harness up as a launch Go can start a connector for:
// its execution fence recovered, its engine of the window's build.
async function harness({ recovered = false } = {}) {
  const base = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-connector-key-")),
  );
  roots.push(base);
  // As the desktop lays out its data: Go keeps the key beside the state.
  const settings = new ProductSettingsStore({
    root: path.join(base, "farol-state"),
  });
  const keyFile = path.join(
    base,
    "farol-private",
    "secure-mcp-connector",
    "control-plane-api-key",
  );
  let sequence = 0;
  const service = new ProductConfigurationService(settings, {
    taskModelPolicy: fixtureTaskModelPolicy,
    now: () => "2026-09-16T10:00:00.000Z",
    id: () => `00000000-0000-4000-8000-${String(++sequence).padStart(12, "0")}`,
  });
  services.push(service);
  // A tunnel is started only by an engine of a hex build, the window's own.
  const buildId = "a".repeat(64);
  // Go shows the owner's Stop only in a profile whose ledger it can settle.
  if (recovered)
    service.engine = { ...buildEngine(base, buildId), mutations: true };
  await service.initialize();
  const asked = vi.spyOn(service, "custody");
  const admission = admissionFixture({}).desktopAdmission;
  const failure = (error: string) =>
    ProductConfigurationResultSchema.parse({
      ok: false,
      error,
      snapshot: service.snapshot(),
    });
  // Go's connection owner over the same core, told the desktop facts once.
  let linked: { core: unknown; bridge: ConnectionBridge } | undefined;
  const connection = () => linked?.bridge ?? null;
  const link = async () => {
    const core = service.core!;
    if (linked?.core === core) return;
    linked = {
      core,
      bridge: new ConnectionBridge(core.client, {
        refresh: () => core.documents.refresh(),
      }),
    };
    await tell();
  };
  // Newer than what the core was told as it was opened.
  const tell = () =>
    service.core!.client.request(
      "computer.desktop.facts",
      {
        counter: "2",
        quit: false,
        update: false,
        agent: false,
        configuring: false,
        fresh: true,
        ...(recovered ? { fence: { status: "reconciled" } } : {}),
        resources: {
          executable: process.execPath,
          directory: base,
          pinned: false,
          home: base,
          temp: base,
        },
      },
      { operationId: randomUUID() },
    );
  const connect = vi.fn();
  const commands = createConnectorCommands({
    connection: () => {
      const bridge = connection();
      return (
        bridge && {
          start: bridge.start.bind(bridge),
          stop: bridge.stop.bind(bridge),
          connect: (input) => {
            connect(input);
            return bridge.connect(input);
          },
        }
      );
    },
    desktopAdmission: admission,
    setStartInFlight: () => {},
    operationsStore: () => ({ record() {} }) as never,
    configurationFailure: failure,
    observeStatus: () => {},
  });
  // Every publication of the recovery statement to the window.
  const recoveryChanged = vi.fn();
  const handler = createConfigurationConnector({
    credentialRecoveryChanged: recoveryChanged,
    configuration: () => service,
    configurationFailure: failure,
    desktopAdmission: admission,
    buildIdentity: () => ({ buildId }),
    connectorCommands: () => commands,
    deliverConfigurationReply: (
      _kind: string,
      value: ProductConfigurationResult,
    ) => value,
    // One test-only cast admits the partial owner: each case drives only the
    // credential routes, and any other port would fail loudly.
  } as unknown as ConfigurationConnectorPorts);
  const configure = (runtimeKey: string | null, tunnelId = "replacement") =>
    handler.configureAdmittedConnector({
      kind: "connector.configure",
      tunnelId,
      runtimeKey,
    });
  return {
    base,
    service,
    handler,
    admission,
    asked,
    connect,
    commands,
    link,
    connection,
    recoveryChanged,
    keyFile,
    configure,
    // Over a core that was told of the desktop.
    keyed: async (runtimeKey: string | null, tunnelId?: string) => {
      await link();
      return configure(runtimeKey, tunnelId);
    },
    // `recovery` is the fence a retry claims; absent for a fresh save.
    saveAndConnect: (
      runtimeKey: string,
      recovery?: {
        generation: number;
        revision: number;
        tunnelId: string | null;
      } | null,
    ) =>
      link().then(() =>
        handler.configureSaveAndConnect({
          kind: "connector.save-and-connect",
          operationId: "11111111-1111-4111-8111-111111111111",
          buildId,
          tunnelId: "replacement",
          runtimeKey,
          ...(recovery ? { recovery } : {}),
        }),
      ),
  };
}

// A local script as tunnel-client: it listens on loopback only and takes no
// tunnel, account or key. Every command but `run` succeeds and does nothing.
async function standInTunnelClient(directory: string) {
  const executablePath = path.join(directory, "tunnel-client");
  const body = [
    `#!${process.execPath}`,
    'if (process.argv[2] !== "run") process.exit(0);',
    'const fs = require("node:fs");',
    "const option = (name) => process.argv[process.argv.indexOf(name) + 1];",
    'fs.writeFileSync(option("--pid.file"), String(process.pid));',
    'const server = require("node:http").createServer((request, response) => response.end("ok"));',
    'server.listen(0, "127.0.0.1", () => {',
    '  const file = option("--health.url-file");',
    '  fs.writeFileSync(file + ".tmp", `http://127.0.0.1:${server.address().port}\\n`, { mode: 0o600 });',
    '  fs.renameSync(file + ".tmp", file);',
    "});",
  ].join("\n");
  await fs.writeFile(executablePath, body, { mode: 0o700 });
  return {
    executablePath,
    executableSha256: createHash("sha256").update(body).digest("hex"),
    version: "0.0.16",
    protocol: "openai-tunnel-client/v1",
  };
}

function connected(snapshot: ProductConfigurationSnapshot) {
  if (snapshot.status !== "ready") throw new Error("settings missing");
  const { setup, connectors, revision } = snapshot.settings;
  return { ...connectors.secureMcp, connect: setup.connect, revision };
}

describe("a connector key change over the real core", () => {
  it("saves the key and the tunnel in Go", async () => {
    const h = await harness();

    expect(await h.keyed(NEW_KEY)).toMatchObject({ ok: true });

    expect(await fs.readFile(h.keyFile, "utf8")).toBe(NEW_KEY);
    expect((await fs.stat(h.keyFile)).mode & 0o777).toBe(0o600);
    expect(connected(h.service.snapshot())).toMatchObject({
      tunnelId: "replacement",
      credential: "stored",
      connect: { outcomeUnknown: false },
    });
    expect(h.handler.credentialRecovery()).toBeNull();
    expect(h.recoveryChanged).not.toHaveBeenCalled();
  });

  it("asks nothing where Go cannot be told of the desktop", async () => {
    const h = await harness();
    vi.spyOn(h.admission, "told").mockResolvedValue(false);

    expect(await h.keyed(NEW_KEY)).toMatchObject({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
    });

    expect(h.asked).not.toHaveBeenCalled();
    expect(h.admission.occupied("connector-task")).toBe(false);
  });

  it("asks nothing beside another connector command of this window", async () => {
    const h = await harness();
    const other = h.admission.reserveAdmitted("connector-task");

    expect(await h.keyed(NEW_KEY)).toMatchObject({
      ok: false,
      error: "CONNECTOR_ALREADY_RUNNING",
    });

    expect(h.asked).not.toHaveBeenCalled();
    other.release();
  });

  // Go judges this from what it holds itself, not from what a request says.
  // That a connector which runs or lost an answer keeps its key is Go's
  // TestTheProcessIsWhatItsOwnersHold; the running one is also tried below.
  it("is refused while another holds the authority and writes no key", async () => {
    const h = await harness();
    const held = await h.service.core!.client.request(
      "computer.authority.hold",
      { kind: "update" },
      { id: randomUUID(), operationId: randomUUID() },
    );
    expect(held.data).toMatchObject({ status: "done" });
    const before = h.service.snapshot();

    expect(await h.keyed(NEW_KEY)).toMatchObject({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    });

    await expect(fs.stat(h.keyFile)).rejects.toMatchObject({ code: "ENOENT" });
    expect(h.service.snapshot()).toEqual(before);
  });

  it("saves through the Setup form and asks Go to start over the saved key", async () => {
    const h = await harness();

    const reply = await h.saveAndConnect(NEW_KEY);

    expect(await fs.readFile(h.keyFile, "utf8")).toBe(NEW_KEY);
    // No tunnel client is verified here: the key is kept, the start is not.
    expect(reply.connectorSetup).toMatchObject({
      state: "refused",
      credentials: "saved",
      connection: "refused",
    });
    expect(h.connect).toHaveBeenCalledOnce();
    expect(connected(reply.snapshot)).toMatchObject({
      tunnelId: "replacement",
      credential: "stored",
    });
    expect(JSON.stringify(reply)).not.toContain(NEW_KEY);
  });

  it("starts the saved connector over a stand-in tunnel client and stops it", async () => {
    const h = await harness({ recovered: true });
    expect(
      await h.service.recordSecureMcpTunnelClient(
        await standInTunnelClient(h.base),
      ),
    ).toMatchObject({ ok: true });

    const reply = await h.saveAndConnect(NEW_KEY);

    expect(reply.connectorSetup).toMatchObject({
      state: "completed",
      credentials: "saved",
      connection: "connected",
    });
    expect(connected(reply.snapshot).runtime).toMatchObject({
      state: "ready",
    });
    expect(await h.connection()!.read()).toMatchObject({
      running: true,
      unresolved: false,
      starting: false,
      session: { open: true },
    });
    // A running connector keeps its key, though the desktop's own state here
    // says that nothing runs.
    expect(await h.keyed(`${NEW_KEY}-second`)).toMatchObject({
      ok: false,
      error: "CONNECTOR_STOP_REQUIRED",
    });
    expect(await fs.readFile(h.keyFile, "utf8")).toBe(NEW_KEY);
    // What the window reads of the connector, over the session Go shows.
    const client = h.service.core!.client;
    const views = new ConnectorHostBridge(
      client,
      client.verifiedContext,
      connected(reply.snapshot).runtime!.buildId,
      () => h.connection()!.session,
    );
    const open = views.currentBinding!;
    expect(open).toBeDefined();
    await expect(views.observeHealth(open.runtimeId)).resolves.toMatchObject({
      binding: open,
    });
    await expect(views.observePolling({ cycles: "1" })).resolves.toMatchObject({
      binding: open,
    });
    await expect(views.verification()).resolves.toMatchObject({
      binding: open,
    });

    expect(await h.commands.stop()).toMatchObject({ ok: true });

    expect(await h.connection()!.read()).toMatchObject({
      running: false,
      unresolved: false,
      session: { open: false, ended: "owner" },
    });
    expect(connected(h.service.snapshot()).runtime).toBeNull();
    expect(views.currentBinding).toBeUndefined();
    await expect(
      views.observeOwnerStoppedHealth(views.ownerStoppedBinding!),
    ).resolves.toMatchObject({ state: "stopped", reason: "owner_stopped" });
  }, 300_000);

  it("asks Go's start and stop and reads what Go shows", async () => {
    const h = await harness();
    await h.link();

    // Nothing is configured: Go refuses and the window is told so.
    const started = await h.commands.start(false);
    expect(started).toMatchObject({ ok: false });
    if (!started.ok)
      expect(mappedOperationOutcome(started.error)).toBe("refused");
    expect(await h.commands.stop()).toMatchObject({ ok: true });
    expect(await h.connection()!.read()).toMatchObject({
      running: false,
      unresolved: false,
      starting: false,
    });
  });

  it("refuses a claim of a recovery Go does not hold, and writes no key", async () => {
    const h = await harness();

    const reply = await h.saveAndConnect(NEW_KEY, {
      generation: 1,
      revision: 1,
      tunnelId: "replacement",
    });

    expect(reply).toMatchObject({
      ok: false,
      error: "CONNECTOR_RECOVERY_STALE",
      connectorSetup: { state: "refused", code: "CONNECTOR_RECOVERY_STALE" },
    });
    await expect(fs.stat(h.keyFile)).rejects.toMatchObject({ code: "ENOENT" });
  });
});

// What the desktop does with the key owner's statement. The statements are
// scripted over a document fenced as a failed settlement leaves it; Go's own
// judgement of them is tested in Go.
async function fenced() {
  const h = await harness();
  const snapshot = h.service.snapshot();
  if (snapshot.status !== "ready") throw new Error("settings missing");
  await h.service.seed({
    ...snapshot.settings,
    setup: {
      ...snapshot.settings.setup,
      connect: { ...snapshot.settings.setup.connect, outcomeUnknown: true },
    },
  });
  const held = connected(h.service.snapshot());
  const recovery = {
    generation: held.generation,
    revision: held.revision,
    tunnelId: "replacement" as string | null,
  };
  const answers = (answer: CustodyReply) =>
    h.asked.mockResolvedValueOnce({
      result:
        answer.status === "done"
          ? { ok: true, snapshot: h.service.snapshot() }
          : {
              ok: false,
              error:
                answer.status === "unknown"
                  ? "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN"
                  : (answer.code as "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"),
              snapshot: h.service.snapshot(),
            },
      answer,
    });
  const stated = (held: typeof recovery | null): CustodyReply => ({
    status: "refused",
    code: "SETTINGS_WRITE_FAILED",
    recovery: held && {
      generation: String(held.generation),
      revision: String(held.revision),
      ...(held.tunnelId === null ? {} : { tunnelId: held.tunnelId }),
    },
  });
  return { ...h, recovery, answers, stated };
}

describe("credential recovery publication", () => {
  it("publishes what Go says a retry can settle, and announces it once", async () => {
    const h = await fenced();
    expect(h.handler.credentialRecovery()).toBeNull();
    h.answers(h.stated(h.recovery));

    await h.keyed(NEW_KEY);

    expect(h.handler.credentialRecovery()).toEqual(h.recovery);
    h.handler.credentialRecovery();
    h.answers(h.stated(h.recovery));
    await h.keyed(NEW_KEY);
    expect(h.recoveryChanged).toHaveBeenCalledOnce();
  });

  it("keeps the statement over a lost answer and drops it when Go says none", async () => {
    const h = await fenced();
    h.answers(h.stated(h.recovery));
    await h.keyed(NEW_KEY);
    h.answers({ status: "unknown" });

    const lost = await h.keyed(NEW_KEY);

    expect(lost).toMatchObject({
      ok: false,
      error: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
    });
    if (!lost.ok) expect(mappedOperationOutcome(lost.error)).toBe("unknown");
    expect(h.handler.credentialRecovery()).toEqual(h.recovery);

    h.answers(h.stated(null));
    await h.keyed(NEW_KEY);
    expect(h.handler.credentialRecovery()).toBeNull();
    expect(h.recoveryChanged).toHaveBeenCalledTimes(2);
  });

  it("drops the statement once another Settings write moves the revision", async () => {
    const h = await fenced();
    h.answers(h.stated(h.recovery));
    await h.keyed(NEW_KEY);
    const before = h.service.snapshot();
    if (before.status !== "ready") throw new Error("settings missing");
    expect(
      await h.service.updateGeneral({
        ...before.settings.general,
        sidebarDefault: "rail",
      }),
    ).toMatchObject({ ok: true });

    expect(h.handler.credentialRecovery()).toBeNull();
    expect(h.recoveryChanged).toHaveBeenCalledTimes(2);
  });

  it("never states a recovery over a document that is not fenced", async () => {
    const h = await fenced();
    const before = h.service.snapshot();
    if (before.status !== "ready") throw new Error("settings missing");
    await h.service.seed({
      ...before.settings,
      setup: {
        ...before.settings.setup,
        connect: { ...before.settings.setup.connect, outcomeUnknown: false },
      },
    });
    h.answers(h.stated(h.recovery));

    await h.keyed(NEW_KEY);

    expect(h.handler.credentialRecovery()).toBeNull();
  });

  it.each([["replacement"], [null]])(
    "offers the window one retry over the fence it was told about (tunnel %s)",
    async (tunnelId) => {
      const h = await fenced();
      const recovery = { ...h.recovery, tunnelId };
      h.answers(h.stated(recovery));
      await h.keyed(NEW_KEY);
      // What the window holds: the fenced document and the statement about it.
      const window = (
        credentialRecovery: typeof recovery | null,
      ): WindowSnapshot => ({
        ...initial,
        status: "current",
        runtime: "ready",
        buildId: "a".repeat(64),
        configuration: h.service.snapshot(),
        credentialRecovery,
      });
      const shown = h.handler.credentialRecovery();
      expect(commandAllowed(window(shown), "connector.save-and-connect")).toBe(
        true,
      );
      expect(commandAllowed(window(shown), "connector.start")).toBe(false);
      // Without the statement a key may still name the bare fence, for Go to
      // judge, and nothing else passes it.
      expect(commandAllowed(window(null), "connector.save-and-connect")).toBe(
        true,
      );
      expect(commandAllowed(window(null), "connector.start")).toBe(false);

      await h.saveAndConnect(NEW_KEY, shown);

      expect(h.connect).toHaveBeenCalledExactlyOnceWith({
        tunnelId: "replacement",
        key: NEW_KEY,
        recovery: {
          generation: String(recovery.generation),
          revision: String(recovery.revision),
          ...(tunnelId === null ? {} : { tunnelId }),
        },
      });
    },
  );

  it("keeps a fenced document unknown when neither side names a recovery", async () => {
    const h = await fenced();

    const reply = await h.saveAndConnect(NEW_KEY);

    expect(reply).toMatchObject({ ok: false });
    await expect(fs.stat(h.keyFile)).rejects.toMatchObject({ code: "ENOENT" });
    expect(connected(h.service.snapshot()).connect.outcomeUnknown).toBe(true);
  });
});
