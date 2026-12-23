import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { PrivateConnectorKeyStore } from "../connector/key";
import { ProductSettingsStore } from "./product";
import {
  goSettingsRules,
  RuledConfigurationService as ProductConfigurationService,
} from "../../../tests/support/rules";
import type { SettingsRules } from "./policy";
import { mappedOperationOutcome } from "../renderer/operation-outcomes";
import { fixtureTaskSettingsCompare } from "../../../tests/fixtures/task-settings-projection";
import { fixtureTaskModelPolicy } from "../../../tests/fixtures/task-policy";
import { AuthorityTransitionReservation } from "../host/transition";
import { admissionFixture } from "../../../tests/support/desktop-admission";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../../../tests/fixtures/guided-onboarding";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
  type ProductConfigurationSnapshot,
} from "../../../src/pkg/product-settings/contract";
import {
  createConfigurationConnector,
  type ConfigurationConnectorPorts,
} from "./connector";
import { commandAllowed } from "../../../src/ui/renderer/command-eligibility";
import type { WindowSnapshot } from "../../../src/ui/renderer/contract";
import { initial } from "../renderer/snapshot";

// These scripted ports cover command routing only. They do not qualify native
// startup, credentials, filesystem Stop, a live provider or a production profile.
function fixture() {
  const snapshot = { status: "error", error: "SETTINGS_READ_FAILED" } as const;
  const result = ProductConfigurationResultSchema.parse({ ok: true, snapshot });
  const start = vi.fn(async () => result);
  const verifyClient = vi.fn(async () => result);
  const selected = vi.fn(async () => "cancelled");
  const boundary = {
    configuration: () => ({ snapshot: () => snapshot }),
    configurationFailure: (error: string) =>
      ProductConfigurationResultSchema.parse({ ok: false, error, snapshot }),
    startSecureMcpConnector: start,
    selectedTunnelClientExecutable: selected,
    verifyTunnelClientExecutable: verifyClient,
  };
  // One test-only cast admits partial owners. Each test may call only the
  // explicitly scripted ports; a missing port fails rather than hiding effects.
  const handler = createConfigurationConnector(
    boundary as unknown as ConfigurationConnectorPorts,
  );
  return { handler, result, start, verifyClient, selected };
}

describe("connector configuration command routing", () => {
  it.each([
    ["connector.start", false],
    ["connector.repair", true],
  ] as const)(
    "keeps %s on its existing single start path",
    async (kind, repair) => {
      const f = fixture();
      expect(await f.handler.configureAdmittedConnector({ kind })).toBe(
        f.result,
      );
      expect(f.start).toHaveBeenCalledExactlyOnceWith(repair);
      expect(f.verifyClient).not.toHaveBeenCalled();
    },
  );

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
  const authorityTransitions = new AuthorityTransitionReservation();
  const active: (string | null)[] = [];
  const events: string[] = [];
  const result = ProductConfigurationResultSchema.parse({ ok: true, snapshot });
  const custody = vi.fn(async () => {
    events.push("custody");
    return { restricted: false };
  });
  const save = vi.fn(async () => {
    expect(desktopAdmission.occupied("connector-task")).toBe(true);
    expect(authorityTransitions.current()).toBe("authority-change");
    events.push("save");
    return result;
  });
  const start = vi.fn(async () => {
    expect(desktopAdmission.occupied("connector-task")).toBe(true);
    expect(authorityTransitions.current()).toBe("authority-change");
    events.push("start");
    return ProductConfigurationResultSchema.parse({
      ok: true,
      snapshot,
      evidence: {
        kind: "connector.runtime",
        state: "ready",
        runtimeGeneration:
          settings.connectors.secureMcp.runtime!.runtimeGeneration,
        computerGeneration: settings.computer.generation,
        buildId: fixtureBuildId,
      },
    });
  });
  const boundary = {
    desktopAdmission,
    authorityTransitions,
    setActiveAuthorityChangeKind: (kind: string | null) => active.push(kind),
    desktopGoCore: () => ({ observeOriginalStop: custody }),
    configuration: () => ({ snapshot: () => snapshot }),
    connectorCredentialStore: () => ({}),
    secureMcpConnectorRuntime: () => ({
      hasUnresolvedEffect: () => false,
      isRunning: () => false,
    }),
    buildIdentity: () => ({ buildId: fixtureBuildId }),
    configurationFailure: (error: string) =>
      ProductConfigurationResultSchema.parse({ ok: false, error, snapshot }),
    observeConnectorStart: async (
      work: () => Promise<ProductConfigurationResult>,
    ) => {
      events.push("observed-start");
      return work();
    },
    configureAdmittedProduct: save,
    startAdmittedSecureMcpConnector: start,
    deliverConfigurationReply: (
      _kind: string,
      value: ProductConfigurationResult,
    ) => value,
  };
  // Identity-bearing owner objects are partial scripted doubles at this one
  // test-only boundary. The real coordinator, result parser and admissions run.
  const handler = createConfigurationConnector(
    boundary as unknown as ConfigurationConnectorPorts,
  );
  return {
    command,
    handler,
    desktopAdmission,
    authorityTransitions,
    active,
    events,
    custody,
    save,
    start,
    snapshot,
  };
}

describe("connector Setup composition", () => {
  it("holds both reservations from original Stop custody through Save and Start", async () => {
    const f = setupFixture();
    const result = await f.handler.configureSaveAndConnect(f.command);
    expect(result).toMatchObject({
      ok: true,
      connectorSetup: {
        state: "completed",
        credentials: "saved",
        connection: "connected",
        externalVerification: "not-proven",
      },
    });
    expect(f.events).toEqual(["custody", "observed-start", "save", "start"]);
    expect(f.save).toHaveBeenCalledExactlyOnceWith({
      kind: "connector.configure",
      tunnelId: f.command.tunnelId,
      runtimeKey: f.command.runtimeKey,
    });
    expect(f.start).toHaveBeenCalledExactlyOnceWith(false);
    expect(f.active).toEqual(["connector.save-and-connect", null]);
    expect(f.desktopAdmission.occupied("connector-task")).toBe(false);
    expect(f.desktopAdmission.configurationRequests).toBe(0);
    expect(f.authorityTransitions.current()).toBeNull();
  });

  it("keeps unresolved original Stop custody ahead of both effects", async () => {
    const f = setupFixture();
    f.custody.mockResolvedValue({ restricted: true });
    expect(await f.handler.configureSaveAndConnect(f.command)).toMatchObject({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
      connectorSetup: {
        state: "refused",
        credentials: "not-started",
        connection: "not-started",
      },
    });
    expect(f.events).toEqual([]);
    expect(f.save).not.toHaveBeenCalled();
    expect(f.start).not.toHaveBeenCalled();
    expect(f.active).toEqual(["connector.save-and-connect", null]);
    expect(f.desktopAdmission.configurationRequests).toBe(0);
    expect(f.desktopAdmission.occupied("connector-task")).toBe(false);
    expect(f.authorityTransitions.current()).toBeNull();
  });

  it("retains credential UNKNOWN without issuing Start or retrying Save", async () => {
    const f = setupFixture();
    f.save.mockResolvedValue(
      ProductConfigurationResultSchema.parse({
        ok: false,
        error: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
        snapshot: f.snapshot,
      }),
    );
    expect(await f.handler.configureSaveAndConnect(f.command)).toMatchObject({
      ok: false,
      error: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
      connectorSetup: { state: "unknown", connection: "not-started" },
    });
    expect(f.save).toHaveBeenCalledOnce();
    expect(f.start).not.toHaveBeenCalled();
    expect(f.desktopAdmission.configurationRequests).toBe(0);
    expect(f.desktopAdmission.occupied("connector-task")).toBe(false);
    expect(f.authorityTransitions.current()).toBeNull();
  });
});

// Real Settings service and real private key store over disposable temp roots.
// Only the credential owner's ports are scripted; no installed profile, real
// keychain or live connector is touched.

const OLD_KEY = "fixture-old-connector-key";
const NEW_KEY = "fixture-new-connector-key";
const OTHER_KEY = "fixture-other-connector-key";
const roots: string[] = [];

afterEach(async () => {
  vi.restoreAllMocks();
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

async function harness() {
  // The settings rules, Go's until a test loses them.
  const rules: { ask: SettingsRules } = { ask: goSettingsRules };
  const base = await fs.mkdtemp(
    path.join(os.tmpdir(), "farol-connector-fence-"),
  );
  roots.push(base);
  const keyRoot = path.join(base, "private-key");
  const settings = new ProductSettingsStore({ root: path.join(base, "state") });
  let sequence = 0;
  const service = new ProductConfigurationService(settings, {
    taskModelPolicy: fixtureTaskModelPolicy,
    taskSettingsCompare: fixtureTaskSettingsCompare,
    now: () => "2026-09-16T10:00:00.000Z",
    id: () => `00000000-0000-4000-8000-${String(++sequence).padStart(12, "0")}`,
    settingsRules: (...args) => rules.ask(...args),
  });
  await service.initialize();
  const hooks: { beforeCommit: () => Promise<void> } = {
    beforeCommit: async () => undefined,
  };
  const credentials = new PrivateConnectorKeyStore(
    { root: keyRoot },
    { beforeCommit: () => hooks.beforeCommit() },
  );
  const storeSpy = vi.spyOn(credentials, "store");
  const admission = admissionFixture({}).desktopAdmission;
  const buildId = "a".repeat(64);
  const failure = (error: string) =>
    ProductConfigurationResultSchema.parse({
      ok: false,
      error,
      snapshot: service.snapshot(),
    });
  const start = vi.fn(async () => failure("CONNECTOR_START_FAILED"));
  // Every publication the credential owner asks main to make to the window.
  const recoveryChanged = vi.fn();
  const handler = createConfigurationConnector({
    credentialRecoveryChanged: recoveryChanged,
    configuration: () => service,
    connectorCredentialStore: () => credentials,
    secureMcpConnectorRuntime: () => ({
      hasUnresolvedEffect: () => false,
      isRunning: () => false,
    }),
    configurationFailure: failure,
    desktopAdmission: admission,
    authorityTransitions: new AuthorityTransitionReservation(),
    setActiveAuthorityChangeKind: () => undefined,
    desktopGoCore: () => ({
      observeOriginalStop: async () => ({ restricted: false }),
    }),
    buildIdentity: () => ({ buildId }),
    observeConnectorStart: (work: () => Promise<ProductConfigurationResult>) =>
      work(),
    // The Setup form's save step is the same credential owner route.
    configureAdmittedProduct: (command: ProductConfigurationCommand) =>
      command.kind === "connector.configure"
        ? handler.configureAdmittedConnector(command)
        : Promise.resolve(failure("SETTINGS_INPUT_INVALID")),
    startAdmittedSecureMcpConnector: start,
    deliverConfigurationReply: (
      _kind: string,
      value: ProductConfigurationResult,
    ) => value,
    // One test-only cast admits the partial owner: each case drives only the
    // credential routes, and any other port would fail loudly.
  } as unknown as ConfigurationConnectorPorts);
  await credentials.store(OLD_KEY);
  storeSpy.mockClear();
  await service.configureSecureMcpTunnel({ tunnelId: "original" });
  await service.recordSecureMcpCredential("stored");
  const keyFile = path.join(keyRoot, "control-plane-api-key");
  // The real read, bound before any test replaces `settings.load`.
  const load = settings.load.bind(settings);
  return {
    load,
    rules,
    settings,
    service,
    credentials,
    handler,
    hooks,
    storeSpy,
    keyFile,
    start,
    recoveryChanged,
    configure: (runtimeKey: string | null, tunnelId = "replacement") =>
      handler.configureAdmittedConnector({
        kind: "connector.configure",
        tunnelId,
        runtimeKey,
      }),
    // `recovery` is the fence identity a retry claims; absent for a fresh save.
    saveAndConnect: (
      runtimeKey: string,
      tunnelId = "replacement",
      recovery?: {
        generation: number;
        revision: number;
        tunnelId: string | null;
      } | null,
    ) =>
      handler.configureSaveAndConnect({
        kind: "connector.save-and-connect",
        operationId: "11111111-1111-4111-8111-111111111111",
        buildId,
        tunnelId,
        runtimeKey,
        ...(recovery ? { recovery } : {}),
      }),
    key: () => fs.readFile(keyFile, "utf8"),
  };
}

// The key is stored but the completion save is refused: the fence stays and
// the credential owner holds the proof that the new key is the stored one.
async function failedCompletion() {
  const h = await harness();
  const save = h.settings.save.bind(h.settings);
  let saves = 0;
  vi.spyOn(h.settings, "save").mockImplementation(async (...args) => {
    if (++saves === 2) throw new Error("synthetic completion save failure");
    return save(...args);
  });
  const failed = await h.configure(NEW_KEY);
  expect(failed).toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
  expect(connectState(failed.snapshot).outcomeUnknown).toBe(true);
  return h;
}

// An unrelated Settings write persists the next revision, but its readback and
// the fallback load both fail, so the service's cache stays one revision behind
// the disk. Returns the durable document that the cache has not seen.
async function newerDurableRevision(h: Awaited<ReturnType<typeof harness>>) {
  const before = h.service.snapshot();
  if (before.status !== "ready") throw new Error("settings missing");
  vi.spyOn(h.settings, "load")
    .mockRejectedValueOnce(new Error("synthetic readback failure"))
    .mockRejectedValueOnce(new Error("synthetic fallback failure"));
  const written = await h.service.updateGeneral({
    ...before.settings.general,
    sidebarDefault:
      before.settings.general.sidebarDefault === "rail" ? "full" : "rail",
  });
  expect(written).toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
  const durable = await h.settings.load();
  if (durable === null) throw new Error("settings missing");
  expect(durable.revision).toBe(before.settings.revision + 1);
  const cached = h.service.snapshot();
  if (cached.status !== "ready") throw new Error("settings missing");
  expect(cached.settings.revision).toBe(before.settings.revision);
  return durable;
}

// Fails only the second Settings read from now on: the settlement's durable
// check reads once and sees the newer document, then the reload that follows
// fails, so nothing but the classified mismatch tells the owner what happened.
function failSecondRead(h: Awaited<ReturnType<typeof harness>>) {
  let reads = 0;
  vi.spyOn(h.settings, "load").mockImplementation(async () => {
    if (++reads === 2) throw new Error("synthetic reload failure");
    return h.load();
  });
}

function connectState(snapshot: ProductConfigurationSnapshot) {
  if (snapshot.status !== "ready") throw new Error("settings missing");
  return snapshot.settings.setup.connect;
}

describe("credential replacement fence settlement", () => {
  it("(a) releases the fence when the first Settings readback after the begin write fails", async () => {
    const h = await harness();
    vi.spyOn(h.settings, "load").mockRejectedValueOnce(
      new Error("synthetic first readback failure"),
    );

    const failed = await h.configure(NEW_KEY);

    expect(failed).toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
    // The key store was never invoked, so the old key is provably intact.
    expect(h.storeSpy).not.toHaveBeenCalled();
    expect(await h.key()).toBe(OLD_KEY);
    expect(connectState(h.service.snapshot()).outcomeUnknown).toBe(false);

    const retried = await h.configure(NEW_KEY);
    expect(retried.ok).toBe(true);
    expect(await h.key()).toBe(NEW_KEY);
    expect(connectState(retried.snapshot).outcomeUnknown).toBe(false);
  });

  it("(b) releases the fence when the key store fails before its rename", async () => {
    const h = await harness();
    h.hooks.beforeCommit = async () => {
      throw new Error("synthetic failure before rename");
    };

    const failed = await h.configure(NEW_KEY);

    expect(failed).toMatchObject({
      ok: false,
      error: "CONNECTOR_CREDENTIAL_STORE_FAILED",
    });
    expect(await h.key()).toBe(OLD_KEY);
    expect(connectState(failed.snapshot).outcomeUnknown).toBe(false);

    h.hooks.beforeCommit = async () => undefined;
    const retried = await h.configure(NEW_KEY);
    expect(retried.ok).toBe(true);
    expect(await h.key()).toBe(NEW_KEY);
    expect(connectState(retried.snapshot).outcomeUnknown).toBe(false);
  });

  it("(c) lets a retry settle the known-new key when the completion save fails", async () => {
    const h = await harness();
    const save = h.settings.save.bind(h.settings);
    let saves = 0;
    vi.spyOn(h.settings, "save").mockImplementation(async (...args) => {
      // The begin write lands; the completion write is refused outright.
      if (++saves === 2) throw new Error("synthetic completion save failure");
      return save(...args);
    });

    const failed = await h.configure(NEW_KEY);

    expect(failed).toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
    expect(await h.key()).toBe(NEW_KEY);
    expect(connectState(failed.snapshot).outcomeUnknown).toBe(true);

    const retried = await h.configure(NEW_KEY);
    expect(retried.ok).toBe(true);
    // The retry settles the fence; it does not write the key a second time.
    expect(h.storeSpy).toHaveBeenCalledOnce();
    expect(await h.key()).toBe(NEW_KEY);
    expect(connectState(retried.snapshot).outcomeUnknown).toBe(false);
    const snapshot = h.service.snapshot();
    if (snapshot.status !== "ready") throw new Error("settings missing");
    expect(snapshot.settings.connectors.secureMcp).toMatchObject({
      tunnelId: "replacement",
      credential: "stored",
    });
  });

  it("(c) refuses to settle when the stored key is no longer the one that was written", async () => {
    const h = await harness();
    const save = h.settings.save.bind(h.settings);
    let saves = 0;
    vi.spyOn(h.settings, "save").mockImplementation(async (...args) => {
      if (++saves === 2) throw new Error("synthetic completion save failure");
      return save(...args);
    });
    await h.configure(NEW_KEY);
    // Another writer replaced the file after the first attempt.
    await fs.writeFile(h.keyFile, OTHER_KEY, { mode: 0o600 });

    const retried = await h.configure(NEW_KEY);

    expect(retried).toMatchObject({
      ok: false,
      error: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
    expect(connectState(retried.snapshot).outcomeUnknown).toBe(true);
  });

  it("(c) refuses to settle a retry that submits a different key", async () => {
    const h = await harness();
    const save = h.settings.save.bind(h.settings);
    let saves = 0;
    vi.spyOn(h.settings, "save").mockImplementation(async (...args) => {
      if (++saves === 2) throw new Error("synthetic completion save failure");
      return save(...args);
    });
    await h.configure(NEW_KEY);

    const retried = await h.configure(OTHER_KEY);

    expect(retried).toMatchObject({
      ok: false,
      error: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
    expect(h.storeSpy).toHaveBeenCalledOnce();
    expect(await h.key()).toBe(NEW_KEY);
  });

  it("(b) retries a failed release on the next command and keeps the fence meanwhile", async () => {
    const h = await harness();
    h.hooks.beforeCommit = async () => {
      throw new Error("synthetic failure before rename");
    };
    const save = h.settings.save.bind(h.settings);
    let saves = 0;
    vi.spyOn(h.settings, "save").mockImplementation(async (...args) => {
      // begin lands; the release write is refused outright.
      if (++saves === 2) throw new Error("synthetic release save failure");
      return save(...args);
    });

    const failed = await h.configure(NEW_KEY);

    expect(failed).toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
    expect(connectState(failed.snapshot).outcomeUnknown).toBe(true);
    expect(await h.key()).toBe(OLD_KEY);

    h.hooks.beforeCommit = async () => undefined;
    const retried = await h.configure(NEW_KEY);
    expect(retried.ok).toBe(true);
    expect(await h.key()).toBe(NEW_KEY);
    expect(connectState(retried.snapshot).outcomeUnknown).toBe(false);
  });

  it("keeps the fence, and never replays the write, when the key store outcome is unknown", async () => {
    const h = await harness();
    // The rename has happened; the failure comes after it.
    const chmod = fs.chmod.bind(fs);
    vi.spyOn(fs, "chmod").mockImplementation(async (target, mode) => {
      if (String(target).endsWith("control-plane-api-key"))
        throw new Error("synthetic post-rename failure");
      return chmod(target, mode);
    });

    const failed = await h.configure(NEW_KEY);

    expect(failed).toMatchObject({
      ok: false,
      error: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
    });
    expect(await h.key()).toBe(NEW_KEY);
    expect(connectState(failed.snapshot).outcomeUnknown).toBe(true);

    const retried = await h.configure(NEW_KEY);
    expect(retried).toMatchObject({
      ok: false,
      error: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
    expect(h.storeSpy).toHaveBeenCalledOnce();
    expect(connectState(retried.snapshot).outcomeUnknown).toBe(true);
  });

  it("(c) refuses a keyless retry and keeps the fence", async () => {
    const h = await failedCompletion();
    const retried = await h.configure(null);

    expect(retried).toMatchObject({
      ok: false,
      error: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
    const snapshot = h.service.snapshot();
    if (snapshot.status !== "ready") throw new Error("settings missing");
    expect(snapshot.settings.setup.connect.outcomeUnknown).toBe(true);
    expect(snapshot.settings.connectors.secureMcp.tunnelId).toBe("original");

    // The exact retry is still available afterwards.
    expect((await h.configure(NEW_KEY)).ok).toBe(true);
  });

  it("(c) refuses a retry that targets a different tunnel", async () => {
    const h = await failedCompletion();
    const retried = await h.configure(NEW_KEY, "elsewhere");

    expect(retried).toMatchObject({
      ok: false,
      error: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
    const snapshot = h.service.snapshot();
    if (snapshot.status !== "ready") throw new Error("settings missing");
    expect(snapshot.settings.setup.connect.outcomeUnknown).toBe(true);
    expect(snapshot.settings.connectors.secureMcp.tunnelId).toBe("original");
    expect(h.storeSpy).toHaveBeenCalledOnce();
  });

  it("(c) settles through the Setup form's save-and-connect retry", async () => {
    const h = await failedCompletion();

    await h.saveAndConnect(
      NEW_KEY,
      "replacement",
      h.handler.credentialRecovery(),
    );

    expect(h.storeSpy).toHaveBeenCalledOnce();
    expect(await h.key()).toBe(NEW_KEY);
    const snapshot = h.service.snapshot();
    if (snapshot.status !== "ready") throw new Error("settings missing");
    expect(snapshot.settings.setup.connect.outcomeUnknown).toBe(false);
    expect(snapshot.settings.connectors.secureMcp).toMatchObject({
      tunnelId: "replacement",
      credential: "stored",
    });
    // The settled save reached Start, as an unfenced save does.
    expect(h.start).toHaveBeenCalledOnce();
  });

  it("(a) settles through the Setup form's save-and-connect retry after a failed release", async () => {
    const h = await harness();
    const save = h.settings.save.bind(h.settings);
    let saves = 0;
    vi.spyOn(h.settings, "save").mockImplementation(async (...args) => {
      // begin lands, its first readback fails, and the release write is refused.
      if (++saves === 2) throw new Error("synthetic release save failure");
      return save(...args);
    });
    vi.spyOn(h.settings, "load").mockRejectedValueOnce(
      new Error("synthetic first readback failure"),
    );
    const failed = await h.configure(NEW_KEY);
    expect(connectState(failed.snapshot).outcomeUnknown).toBe(true);
    expect(h.storeSpy).not.toHaveBeenCalled();

    await h.saveAndConnect(
      NEW_KEY,
      "replacement",
      h.handler.credentialRecovery(),
    );

    expect(await h.key()).toBe(NEW_KEY);
    const snapshot = h.service.snapshot();
    if (snapshot.status !== "ready") throw new Error("settings missing");
    expect(snapshot.settings.setup.connect.outcomeUnknown).toBe(false);
    expect(snapshot.settings.connectors.secureMcp).toMatchObject({
      tunnelId: "replacement",
      credential: "stored",
    });
  });

  it("keeps save-and-connect refused over a fence the credential owner holds no recovery for", async () => {
    const h = await harness();
    const chmod = fs.chmod.bind(fs);
    vi.spyOn(fs, "chmod").mockImplementation(async (target, mode) => {
      if (String(target).endsWith("control-plane-api-key"))
        throw new Error("synthetic post-rename failure");
      return chmod(target, mode);
    });
    await h.configure(NEW_KEY);
    vi.restoreAllMocks();

    await h.saveAndConnect(NEW_KEY);

    expect(h.storeSpy).toHaveBeenCalledOnce();
    expect(h.start).not.toHaveBeenCalled();
    const snapshot = h.service.snapshot();
    if (snapshot.status !== "ready") throw new Error("settings missing");
    expect(snapshot.settings.setup.connect.outcomeUnknown).toBe(true);
  });

  it("(c) refuses once another Settings write has moved the fenced revision", async () => {
    const h = await failedCompletion();
    const before = h.service.snapshot();
    if (before.status !== "ready") throw new Error("settings missing");
    expect(
      (
        await h.service.updateGeneral({
          ...before.settings.general,
          sidebarDefault:
            before.settings.general.sidebarDefault === "rail" ? "full" : "rail",
        })
      ).ok,
    ).toBe(true);

    const retried = await h.configure(NEW_KEY);

    expect(retried).toMatchObject({
      ok: false,
      error: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
    expect(connectState(retried.snapshot).outcomeUnknown).toBe(true);
    expect(h.storeSpy).toHaveBeenCalledOnce();
  });

  it("(b) never releases a fence another Settings write has since changed", async () => {
    const h = await harness();
    h.hooks.beforeCommit = async () => {
      throw new Error("synthetic failure before rename");
    };
    const save = h.settings.save.bind(h.settings);
    let saves = 0;
    vi.spyOn(h.settings, "save").mockImplementation(async (...args) => {
      if (++saves === 2) throw new Error("synthetic release save failure");
      return save(...args);
    });
    await h.configure(NEW_KEY);
    const before = h.service.snapshot();
    if (before.status !== "ready") throw new Error("settings missing");
    expect(before.settings.setup.connect.outcomeUnknown).toBe(true);
    await h.service.updateGeneral({
      ...before.settings.general,
      sidebarDefault:
        before.settings.general.sidebarDefault === "rail" ? "full" : "rail",
    });
    h.hooks.beforeCommit = async () => undefined;

    const retried = await h.configure(NEW_KEY);

    expect(retried).toMatchObject({
      ok: false,
      error: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
    expect(connectState(retried.snapshot).outcomeUnknown).toBe(true);
    expect(await h.key()).toBe(OLD_KEY);
  });

  it("(c) never completes over a newer durable revision the cache has not seen", async () => {
    const h = await failedCompletion();
    const durable = await newerDurableRevision(h);

    const retried = await h.configure(NEW_KEY);

    expect(retried.ok).toBe(false);
    // The file is exactly what the unrelated write left, fence included.
    expect(await h.settings.load()).toEqual(durable);
    expect(durable.setup.connect.outcomeUnknown).toBe(true);
    // The retained recovery can no longer prove it owns the fence.
    expect(await h.configure(NEW_KEY)).toMatchObject({
      ok: false,
      error: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
    expect(await h.settings.load()).toEqual(durable);
    expect(h.storeSpy).toHaveBeenCalledOnce();
  });

  it("(b) never releases over a newer durable revision the cache has not seen", async () => {
    const h = await harness();
    h.hooks.beforeCommit = async () => {
      throw new Error("synthetic failure before rename");
    };
    const save = h.settings.save.bind(h.settings);
    let saves = 0;
    vi.spyOn(h.settings, "save").mockImplementation(async (...args) => {
      if (++saves === 2) throw new Error("synthetic release save failure");
      return save(...args);
    });
    await h.configure(NEW_KEY);
    h.hooks.beforeCommit = async () => undefined;
    const durable = await newerDurableRevision(h);

    const retried = await h.configure(NEW_KEY);

    expect(retried.ok).toBe(false);
    expect(await h.settings.load()).toEqual(durable);
    expect(durable.setup.connect.outcomeUnknown).toBe(true);
    expect(await h.key()).toBe(OLD_KEY);
    expect(await h.configure(NEW_KEY)).toMatchObject({
      ok: false,
      error: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
  });

  it("(c) drops the retained completion when the reload after a durable mismatch also fails", async () => {
    const h = await failedCompletion();
    const durable = await newerDurableRevision(h);
    failSecondRead(h);

    const retried = await h.configure(NEW_KEY);

    expect(retried.ok).toBe(false);
    expect(await h.settings.load()).toEqual(durable);
    // The service adopts the document the check already read, not the stale cache.
    const cached = h.service.snapshot();
    if (cached.status !== "ready") throw new Error("settings missing");
    expect(cached.settings.revision).toBe(durable.revision);
    expect(await h.configure(NEW_KEY)).toMatchObject({
      ok: false,
      error: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
    expect(h.storeSpy).toHaveBeenCalledOnce();
  });

  it("(b) drops the retained release when the reload after a durable mismatch also fails", async () => {
    const h = await harness();
    h.hooks.beforeCommit = async () => {
      throw new Error("synthetic failure before rename");
    };
    const save = h.settings.save.bind(h.settings);
    let saves = 0;
    vi.spyOn(h.settings, "save").mockImplementation(async (...args) => {
      if (++saves === 2) throw new Error("synthetic release save failure");
      return save(...args);
    });
    await h.configure(NEW_KEY);
    h.hooks.beforeCommit = async () => undefined;
    const durable = await newerDurableRevision(h);
    failSecondRead(h);

    const retried = await h.configure(NEW_KEY);

    expect(retried.ok).toBe(false);
    expect(await h.settings.load()).toEqual(durable);
    const cached = h.service.snapshot();
    if (cached.status !== "ready") throw new Error("settings missing");
    expect(cached.settings.revision).toBe(durable.revision);
    expect(await h.configure(NEW_KEY)).toMatchObject({
      ok: false,
      error: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
    expect(await h.key()).toBe(OLD_KEY);
  });
});

// The fenced document the retained recovery is bound to, as the window reads it.
// `tunnelId` is the tunnel a stored key was written for; a release-only
// recovery names none.
function fencedDocument(
  h: Awaited<ReturnType<typeof harness>>,
  tunnelId: string | null,
) {
  const snapshot = h.service.snapshot();
  if (snapshot.status !== "ready") throw new Error("settings missing");
  return {
    generation: snapshot.settings.connectors.secureMcp.generation,
    revision: snapshot.settings.revision,
    tunnelId,
  };
}

// The begin write lands, its first readback fails and the release write is
// refused: the owner holds a retained release for the fenced document.
async function failedRelease() {
  const h = await harness();
  const save = h.settings.save.bind(h.settings);
  let saves = 0;
  vi.spyOn(h.settings, "save").mockImplementation(async (...args) => {
    if (++saves === 2) throw new Error("synthetic release save failure");
    return save(...args);
  });
  vi.spyOn(h.settings, "load").mockRejectedValueOnce(
    new Error("synthetic first readback failure"),
  );
  const failed = await h.configure(NEW_KEY);
  expect(connectState(failed.snapshot).outcomeUnknown).toBe(true);
  return h;
}

describe("credential recovery publication", () => {
  it("publishes nothing before any credential change", async () => {
    const h = await harness();

    expect(h.handler.credentialRecovery()).toBeNull();
    expect(h.recoveryChanged).not.toHaveBeenCalled();
  });

  it("(c) publishes the fenced generation and revision once the completion save fails", async () => {
    const h = await failedCompletion();

    expect(h.handler.credentialRecovery()).toEqual(
      fencedDocument(h, "replacement"),
    );
    expect(h.recoveryChanged).toHaveBeenCalled();
  });

  it("(a) publishes the fenced document after a failed release", async () => {
    const h = await failedRelease();

    // Nothing was written, so no tunnel is bound to the retry.
    expect(h.handler.credentialRecovery()).toEqual(fencedDocument(h, null));
    expect(h.recoveryChanged).toHaveBeenCalled();
  });

  it("announces a changed statement once and never an unchanged one", async () => {
    const h = await failedCompletion();
    const announced = h.recoveryChanged.mock.calls.length;

    h.handler.credentialRecovery();
    h.handler.credentialRecovery();

    expect(h.recoveryChanged).toHaveBeenCalledTimes(announced);
  });

  it("(c) drops the statement and announces it when the retry settles", async () => {
    const h = await failedCompletion();
    const announced = h.recoveryChanged.mock.calls.length;

    expect((await h.configure(NEW_KEY)).ok).toBe(true);

    expect(h.handler.credentialRecovery()).toBeNull();
    expect(h.recoveryChanged.mock.calls.length).toBeGreaterThan(announced);
  });

  it("(a) drops the statement when the retry releases the fence", async () => {
    const h = await failedRelease();

    expect((await h.configure(NEW_KEY)).ok).toBe(true);

    expect(h.handler.credentialRecovery()).toBeNull();
  });

  it("publishes nothing when the key store outcome is unknown", async () => {
    const h = await harness();
    const chmod = fs.chmod.bind(fs);
    vi.spyOn(fs, "chmod").mockImplementation(async (target, mode) => {
      if (String(target).endsWith("control-plane-api-key"))
        throw new Error("synthetic post-rename failure");
      return chmod(target, mode);
    });
    await h.configure(NEW_KEY);
    vi.restoreAllMocks();

    expect(connectState(h.service.snapshot()).outcomeUnknown).toBe(true);
    expect(h.handler.credentialRecovery()).toBeNull();
    expect(h.recoveryChanged).not.toHaveBeenCalled();
  });

  it("(c) drops and announces the statement once another Settings write moves the revision", async () => {
    const h = await failedCompletion();
    const before = h.service.snapshot();
    if (before.status !== "ready") throw new Error("settings missing");
    expect(h.handler.credentialRecovery()).not.toBeNull();
    const announced = h.recoveryChanged.mock.calls.length;
    await h.service.updateGeneral({
      ...before.settings.general,
      sidebarDefault:
        before.settings.general.sidebarDefault === "rail" ? "full" : "rail",
    });

    expect(h.handler.credentialRecovery()).toBeNull();
    expect(h.recoveryChanged.mock.calls.length).toBeGreaterThan(announced);
  });

  it("(c) lets the window's one save-and-connect retry settle the fence it was told about", async () => {
    const h = await failedCompletion();
    const recovery = h.handler.credentialRecovery();
    expect(recovery).toEqual(fencedDocument(h, "replacement"));
    // What the window holds: the fenced document and main's statement about it.
    const window = (credentialRecovery: typeof recovery): WindowSnapshot => ({
      ...initial,
      status: "current",
      runtime: "ready",
      buildId: "a".repeat(64),
      configuration: h.service.snapshot(),
      credentialRecovery,
    });
    expect(commandAllowed(window(recovery), "connector.save-and-connect")).toBe(
      true,
    );
    expect(commandAllowed(window(recovery), "connector.start")).toBe(false);
    expect(commandAllowed(window(null), "connector.save-and-connect")).toBe(
      false,
    );

    await h.saveAndConnect(
      NEW_KEY,
      "replacement",
      h.handler.credentialRecovery(),
    );

    // The retry settled the fence without writing the key a second time...
    expect(h.storeSpy).toHaveBeenCalledOnce();
    expect(connectState(h.service.snapshot()).outcomeUnknown).toBe(false);
    expect(h.start).toHaveBeenCalledOnce();
    // ...and main now says it holds nothing.
    expect(h.handler.credentialRecovery()).toBeNull();
  });
});

describe("a save-and-connect retry carries the fence identity it recovers", () => {
  const stale = (h: Awaited<ReturnType<typeof harness>>) =>
    h.saveAndConnect(OTHER_KEY, "replacement", {
      generation: 1,
      revision: 1,
      tunnelId: "replacement",
    });

  it("refuses a recovery claim after the original completion cleared the fence, and never writes the other key", async () => {
    const h = await failedCompletion();
    // The window shows this recovery, then reopens.
    const shown = h.handler.credentialRecovery();
    expect(shown).not.toBeNull();
    // Meanwhile the original completion settles the fence.
    expect((await h.configure(NEW_KEY)).ok).toBe(true);
    expect(connectState(h.service.snapshot()).outcomeUnknown).toBe(false);

    // The stale recovery form submits a different valid key.
    await h.saveAndConnect(OTHER_KEY, "replacement", shown);

    expect(h.storeSpy).toHaveBeenCalledOnce();
    expect(await h.key()).toBe(NEW_KEY);
    expect(h.start).not.toHaveBeenCalled();
    expect(connectState(h.service.snapshot()).outcomeUnknown).toBe(false);
  });

  it("classifies that refusal as a stale recovery in the reply", async () => {
    const h = await failedCompletion();
    const shown = h.handler.credentialRecovery();
    await h.configure(NEW_KEY);

    const reply = await h.saveAndConnect(OTHER_KEY, "replacement", shown);

    expect(reply).toMatchObject({
      ok: false,
      error: "CONNECTOR_RECOVERY_STALE",
      connectorSetup: {
        state: "refused",
        code: "CONNECTOR_RECOVERY_STALE",
        credentials: "not-started",
      },
    });
  });

  it("settles when the claimed identity is exactly the retained one", async () => {
    const h = await failedCompletion();
    const shown = h.handler.credentialRecovery();

    const reply = await h.saveAndConnect(NEW_KEY, "replacement", shown);

    expect(reply).not.toMatchObject({ error: "CONNECTOR_RECOVERY_STALE" });
    expect(h.storeSpy).toHaveBeenCalledOnce();
    expect(await h.key()).toBe(NEW_KEY);
    expect(connectState(h.service.snapshot()).outcomeUnknown).toBe(false);
    expect(h.start).toHaveBeenCalledOnce();
  });

  it.each([
    ["generation", { generation: 99 }],
    ["revision", { revision: 99 }],
    ["tunnel", { tunnelId: "another-tunnel" }],
    ["tunnel absence", { tunnelId: null }],
  ])(
    "refuses a claim that names another %s, over a held recovery",
    async (_name, change) => {
      const h = await failedCompletion();
      const shown = h.handler.credentialRecovery()!;

      await h.saveAndConnect(NEW_KEY, "replacement", { ...shown, ...change });

      expect(h.storeSpy).toHaveBeenCalledOnce();
      expect(h.start).not.toHaveBeenCalled();
      // The held recovery is untouched and still settles with the right claim.
      expect(connectState(h.service.snapshot()).outcomeUnknown).toBe(true);
      expect(h.handler.credentialRecovery()).toEqual(shown);
    },
  );

  it("refuses a claim when no recovery is held at all", async () => {
    const h = await harness();

    const reply = await stale(h);

    expect(reply).toMatchObject({
      ok: false,
      error: "CONNECTOR_RECOVERY_STALE",
    });
    expect(h.storeSpy).not.toHaveBeenCalled();
    expect(await h.key()).toBe(OLD_KEY);
  });

  it("never lets an unidentified request settle a held recovery", async () => {
    const h = await failedCompletion();

    await h.saveAndConnect(NEW_KEY);

    expect(h.start).not.toHaveBeenCalled();
    expect(connectState(h.service.snapshot()).outcomeUnknown).toBe(true);
    expect(h.handler.credentialRecovery()).not.toBeNull();
  });

  it("still saves a fresh key without a claim when nothing is fenced", async () => {
    const h = await harness();

    await h.saveAndConnect(NEW_KEY);

    expect(await h.key()).toBe(NEW_KEY);
    expect(h.start).toHaveBeenCalledOnce();
  });
});

// The completion save lands, then only its first readback fails. What the
// fallback read returns decides whether Settings may report the key as saved.
describe("a completion whose first readback fails after the save landed", () => {
  type Harness = Awaited<ReturnType<typeof harness>>;
  function failFirstReadbackAfterCompletion(
    h: Harness,
    fallback: "exact" | "different" | "fails",
  ) {
    const save = h.settings.save.bind(h.settings);
    let saves = 0;
    let armed = false;
    let reads = 0;
    vi.spyOn(h.settings, "save").mockImplementation(async (...args) => {
      await save(...args);
      // The begin write is the first save; the completion write is the second.
      if (++saves === 2) armed = true;
    });
    vi.spyOn(h.settings, "load").mockImplementation(async () => {
      if (!armed) return h.load();
      reads += 1;
      if (reads === 1) throw new Error("synthetic first readback failure");
      if (reads === 2 && fallback === "fails")
        throw new Error("synthetic fallback failure");
      const document = await h.load();
      return reads === 2 && fallback === "different" && document
        ? { ...document, revision: document.revision + 1 }
        : document;
    });
  }

  it("records credentials saved and leaves Setup unlocked when the fallback returns the exact document", async () => {
    const h = await harness();
    failFirstReadbackAfterCompletion(h, "exact");

    const reply = await h.saveAndConnect(NEW_KEY);

    expect(reply).toMatchObject({
      connectorSetup: { credentials: "saved" },
    });
    expect(await h.key()).toBe(NEW_KEY);
    expect(connectState(h.service.snapshot()).outcomeUnknown).toBe(false);
    expect(h.handler.credentialRecovery()).toBeNull();
    // The combined command moved on to its connection step.
    expect(h.start).toHaveBeenCalledOnce();

    // Nothing is locked in this window: the next save is an ordinary one.
    vi.restoreAllMocks();
    expect((await h.configure(OTHER_KEY)).ok).toBe(true);
    expect(await h.key()).toBe(OTHER_KEY);
  });

  it("keeps the credential step unconfirmed when the fallback returns a different document", async () => {
    const h = await harness();
    failFirstReadbackAfterCompletion(h, "different");

    const reply = await h.saveAndConnect(NEW_KEY);

    expect(reply).toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
    expect(reply.connectorSetup?.credentials).not.toBe("saved");
    expect(h.start).not.toHaveBeenCalled();
  });

  it("keeps the credential step unconfirmed and the fence held when the fallback fails", async () => {
    const h = await harness();
    failFirstReadbackAfterCompletion(h, "fails");

    const reply = await h.saveAndConnect(NEW_KEY);

    expect(reply).toMatchObject({ ok: false, error: "SETTINGS_WRITE_FAILED" });
    expect(reply.connectorSetup?.credentials).not.toBe("saved");
    expect(h.start).not.toHaveBeenCalled();
    expect(connectState(h.service.snapshot()).outcomeUnknown).toBe(true);
    expect(h.handler.credentialRecovery()).not.toBeNull();
  });
});

describe("Save over lost settings rules", () => {
  const lose = (h: Awaited<ReturnType<typeof harness>>) => {
    h.rules.ask = () => Promise.reject(new Error("core lost"));
  };
  const unknown = (result: ProductConfigurationResult) => {
    expect(result).toMatchObject({
      ok: false,
      error: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
    });
    if (!result.ok)
      expect(mappedOperationOutcome(result.error)).toBe("unknown");
  };

  it("answers unknown after the key is replaced, and keeps the recovery", async () => {
    const h = await harness();
    const store = h.credentials.store.bind(h.credentials);
    h.storeSpy.mockImplementationOnce(async (key) => {
      await store(key);
      lose(h);
    });

    unknown(await h.configure(NEW_KEY));
    expect(await h.key()).toBe(NEW_KEY);
    expect(h.handler.credentialRecovery()).not.toBeNull();

    // Still lost, the retry settles nothing and says the same.
    unknown(await h.configure(NEW_KEY));
    h.rules.ask = goSettingsRules;
    expect((await h.configure(NEW_KEY)).ok).toBe(true);
  });

  it("reads as unknown through the Setup form's receipt", async () => {
    const h = await harness();
    const store = h.credentials.store.bind(h.credentials);
    h.storeSpy.mockImplementationOnce(async (key) => {
      await store(key);
      lose(h);
    });

    const reply = await h.saveAndConnect(NEW_KEY);

    expect(reply).toMatchObject({
      connectorSetup: { state: "unknown", credentials: "unknown" },
    });
    expect(h.start).not.toHaveBeenCalled();
  });

  it("answers unknown when the fence cannot be released", async () => {
    const h = await harness();
    h.hooks.beforeCommit = async () => {
      lose(h);
      throw new Error("synthetic failure before rename");
    };

    unknown(await h.configure(NEW_KEY));
    unknown(await h.configure(NEW_KEY));
    expect(await h.key()).toBe(OLD_KEY);
  });

  it("answers unknown after the tunnel alone was saved", async () => {
    const h = await harness();
    h.rules.ask = async (...args) => {
      const answer = await goSettingsRules(...args);
      lose(h);
      return answer;
    };

    unknown(await h.configure(null));
  });

  it("keeps the refusal's own code before any effect", async () => {
    const h = await harness();
    lose(h);
    expect(await h.configure(NEW_KEY)).toMatchObject({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
    });
    expect(h.storeSpy).not.toHaveBeenCalled();
  });
});

describe("Save over an answer that is not the rule's", () => {
  type Answer = { revision: number; connect: { outcomeUnknown: boolean } };

  // Each case spoils Go's real answer in one way only.
  it.each<[string, (answer: Answer) => unknown]>([
    ["a list", () => []],
    ["nothing", () => ({})],
    ["an unknown field", (answer) => ({ ...answer, extra: true })],
    [
      "a skipped revision",
      (answer) => ({ ...answer, revision: answer.revision + 1 }),
    ],
    [
      "no fence",
      (answer) => ({
        ...answer,
        connect: { ...answer.connect, outcomeUnknown: false },
      }),
    ],
  ])("writes nothing and never calls the key store on %s", async (_, spoil) => {
    const h = await harness();
    const before = await h.settings.load();
    const ask = h.rules.ask;
    h.rules.ask = async (...request) => {
      const ruling = await ask(...request);
      if (ruling.status !== "answered") return ruling;
      return {
        status: "answered",
        patch: JSON.stringify(spoil(JSON.parse(ruling.patch) as Answer)),
      };
    };

    expect(await h.configure(NEW_KEY)).toMatchObject({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
    });
    expect(h.storeSpy).not.toHaveBeenCalled();
    expect(await h.key()).toBe(OLD_KEY);
    expect(await h.settings.load()).toEqual(before);
  });
});
