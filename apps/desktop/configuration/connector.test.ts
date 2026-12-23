import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ProductSettingsStore } from "./product";
import { RuledConfigurationService as ProductConfigurationService } from "../../../tests/support/rules";
import type { CustodyReply } from "../bridge/settings";
import { mappedOperationOutcome } from "../renderer/operation-outcomes";
import { fixtureTaskModelPolicy } from "../../../tests/fixtures/task-policy";
import { AuthorityTransitionReservation } from "../host/transition";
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
  // The key's owner, asked through the settings service.
  const save = vi.fn(
    async (
      _call: string,
      _body: unknown,
    ): Promise<{ result: unknown; answer: CustodyReply }> => {
      expect(desktopAdmission.occupied("connector-task")).toBe(true);
      expect(authorityTransitions.current()).toBe("authority-change");
      events.push("save");
      return { result, answer: { status: "done", recovery: null } };
    },
  );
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
    configuration: () => ({ snapshot: () => snapshot, custody: save }),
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
    // What Go cannot see travels with the request.
    expect(f.save).toHaveBeenCalledExactlyOnceWith("configure", {
      tunnelId: f.command.tunnelId,
      key: f.command.runtimeKey,
      setup: {},
      reserved: true,
      running: false,
      unresolved: false,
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
    f.save.mockResolvedValue({
      result: {
        ok: false,
        error: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
        snapshot: f.snapshot,
      },
      answer: { status: "unknown" },
    });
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

async function harness() {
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
  await service.initialize();
  const asked = vi.spyOn(service, "custody");
  const facts = { running: false, unresolved: false };
  const admission = admissionFixture({}).desktopAdmission;
  const authorityTransitions = new AuthorityTransitionReservation();
  const buildId = "a".repeat(64);
  const failure = (error: string) =>
    ProductConfigurationResultSchema.parse({
      ok: false,
      error,
      snapshot: service.snapshot(),
    });
  const start = vi.fn(async () => failure("CONNECTOR_START_FAILED"));
  // Every publication of the recovery statement to the window.
  const recoveryChanged = vi.fn();
  const handler = createConfigurationConnector({
    credentialRecoveryChanged: recoveryChanged,
    configuration: () => service,
    secureMcpConnectorRuntime: () => ({
      hasUnresolvedEffect: () => facts.unresolved,
      isRunning: () => facts.running,
    }),
    configurationFailure: failure,
    desktopAdmission: admission,
    authorityTransitions,
    setActiveAuthorityChangeKind: () => undefined,
    desktopGoCore: () => ({
      observeOriginalStop: async () => ({ restricted: false }),
    }),
    buildIdentity: () => ({ buildId }),
    observeConnectorStart: (work: () => Promise<ProductConfigurationResult>) =>
      work(),
    startAdmittedSecureMcpConnector: start,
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
    service,
    handler,
    facts,
    asked,
    start,
    recoveryChanged,
    keyFile,
    configure,
    // As the pipeline admits it: under the desktop's one reservation.
    reserved: async (runtimeKey: string | null, tunnelId?: string) => {
      const admitted = await authorityTransitions.withReservation(
        "authority-change",
        () => configure(runtimeKey, tunnelId),
      );
      if (!admitted.admitted) throw new Error("not admitted");
      return admitted.value;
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
      handler.configureSaveAndConnect({
        kind: "connector.save-and-connect",
        operationId: "11111111-1111-4111-8111-111111111111",
        buildId,
        tunnelId: "replacement",
        runtimeKey,
        ...(recovery ? { recovery } : {}),
      }),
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

    expect(await h.reserved(NEW_KEY)).toMatchObject({ ok: true });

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

  it.each([
    ["without the desktop's reservation", {}, "AUTHORITY_CHANGE_IN_PROGRESS"],
    ["while the desktop runs it", { running: true }, "CONNECTOR_STOP_REQUIRED"],
    [
      "over a lost answer of the process",
      { unresolved: true },
      "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    ],
  ] as const)("is refused %s and writes no key", async (name, facts, error) => {
    const h = await harness();
    Object.assign(h.facts, facts);
    const before = h.service.snapshot();

    const reply = name.startsWith("without")
      ? await h.configure(NEW_KEY)
      : await h.reserved(NEW_KEY);

    expect(reply).toMatchObject({ ok: false, error });
    await expect(fs.stat(h.keyFile)).rejects.toMatchObject({ code: "ENOENT" });
    expect(h.service.snapshot()).toEqual(before);
  });

  it("saves through the Setup form and starts over the saved key", async () => {
    const h = await harness();

    const reply = await h.saveAndConnect(NEW_KEY);

    expect(await fs.readFile(h.keyFile, "utf8")).toBe(NEW_KEY);
    expect(h.start).toHaveBeenCalledOnce();
    expect(reply.connectorSetup).toMatchObject({ credentials: "saved" });
    expect(JSON.stringify(reply)).not.toContain(NEW_KEY);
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
    expect(h.start).not.toHaveBeenCalled();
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

    await h.reserved(NEW_KEY);

    expect(h.handler.credentialRecovery()).toEqual(h.recovery);
    h.handler.credentialRecovery();
    h.answers(h.stated(h.recovery));
    await h.reserved(NEW_KEY);
    expect(h.recoveryChanged).toHaveBeenCalledOnce();
  });

  it("keeps the statement over a lost answer and drops it when Go says none", async () => {
    const h = await fenced();
    h.answers(h.stated(h.recovery));
    await h.reserved(NEW_KEY);
    h.answers({ status: "unknown" });

    const lost = await h.reserved(NEW_KEY);

    expect(lost).toMatchObject({
      ok: false,
      error: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
    });
    if (!lost.ok) expect(mappedOperationOutcome(lost.error)).toBe("unknown");
    expect(h.handler.credentialRecovery()).toEqual(h.recovery);

    h.answers(h.stated(null));
    await h.reserved(NEW_KEY);
    expect(h.handler.credentialRecovery()).toBeNull();
    expect(h.recoveryChanged).toHaveBeenCalledTimes(2);
  });

  it("drops the statement once another Settings write moves the revision", async () => {
    const h = await fenced();
    h.answers(h.stated(h.recovery));
    await h.reserved(NEW_KEY);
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

    await h.reserved(NEW_KEY);

    expect(h.handler.credentialRecovery()).toBeNull();
  });

  it.each([["replacement"], [null]])(
    "lets the window's one retry name the fence it was told about (tunnel %s)",
    async (tunnelId) => {
      const h = await fenced();
      const recovery = { ...h.recovery, tunnelId };
      h.answers(h.stated(recovery));
      await h.reserved(NEW_KEY);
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
      expect(commandAllowed(window(null), "connector.save-and-connect")).toBe(
        false,
      );
      h.asked.mockClear();
      // Go settles the fence: the document it answers with is unfenced.
      const fencedSettings = h.service.snapshot();
      if (fencedSettings.status !== "ready")
        throw new Error("settings missing");
      h.asked.mockImplementationOnce(async () => {
        const { settings } = fencedSettings;
        await h.service.seed({
          ...settings,
          setup: {
            ...settings.setup,
            connect: { ...settings.setup.connect, outcomeUnknown: false },
          },
          connectors: {
            ...settings.connectors,
            secureMcp: {
              ...settings.connectors.secureMcp,
              tunnelId: "replacement",
              credential: "stored",
            },
          },
        });
        return {
          result: { ok: true, snapshot: h.service.snapshot() },
          answer: { status: "done", recovery: null },
        };
      });

      await h.saveAndConnect(NEW_KEY, shown);

      expect(h.asked).toHaveBeenCalledExactlyOnceWith("configure", {
        tunnelId: "replacement",
        key: NEW_KEY,
        setup: {
          recovery: {
            generation: String(recovery.generation),
            revision: String(recovery.revision),
            ...(tunnelId === null ? {} : { tunnelId }),
          },
        },
        reserved: true,
        running: false,
        unresolved: false,
      });
      expect(h.start).toHaveBeenCalledOnce();
      expect(h.handler.credentialRecovery()).toBeNull();
    },
  );

  it("asks nothing over a fenced document when neither side names a recovery", async () => {
    const h = await fenced();

    const reply = await h.saveAndConnect(NEW_KEY);

    expect(reply).toMatchObject({
      ok: false,
      error: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
    expect(h.asked).not.toHaveBeenCalled();
    expect(h.start).not.toHaveBeenCalled();
  });

  it("reads a lost answer of the Setup form's save as unknown", async () => {
    const h = await harness();
    h.asked.mockResolvedValueOnce({
      result: {
        ok: false,
        error: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
        snapshot: h.service.snapshot(),
      },
      answer: { status: "unknown" },
    });

    const reply = await h.saveAndConnect(NEW_KEY);

    expect(reply).toMatchObject({
      connectorSetup: { state: "unknown", credentials: "unknown" },
    });
    expect(h.start).not.toHaveBeenCalled();
  });
});
