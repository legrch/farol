import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { mkdtemp, realpath, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { describe, expect, it } from "vitest";

import { ConnectorHostError } from "../../apps/desktop/bridge/connector-host";
import { ProductSettingsStore } from "../../apps/desktop/configuration/product";
import { writeSettings } from "../support/settings";
import {
  goSettingsRules,
  RuledConfigurationService as ProductConfigurationService,
} from "../support/rules";
import {
  attemptGeneration,
  closureAcknowledges,
  recoveryFailureCode,
} from "../../apps/desktop/connector/recovery";
import {
  createUpdateAbortConnectorRecovery,
  planConnectorResume,
  resumeComputerConnector,
} from "../../apps/desktop/connector/resumption";
import { ConnectorRuntimeEffectUnknown } from "../../apps/desktop/connector/remote";
import {
  createConnectorStart,
  type ConnectorStartPorts,
} from "../../apps/desktop/connector/start";
import { DesktopAdmission } from "../../apps/desktop/host/admission";
import { AuthorityTransitionReservation } from "../../apps/desktop/host/transition";
import {
  restartedConnectorAppSelection,
  selectedConnectorApp,
} from "../../src/pkg/product-settings/connector-app-selection";
import {
  type ProductConfigurationSnapshot,
  type ProductSettings,
} from "../../src/pkg/product-settings/contract";
import {
  app,
  attached,
  attachment,
  BUILD,
  challenge,
  challenged,
  configured,
  EARLIER,
  empty,
  facts,
  NOW,
  otherWorkspaceId,
  product,
  ready,
  runtime,
  RUNTIME,
  sha,
  unknownRuntime,
  uuid,
  verification,
  workspaceId,
  type Change,
  type Facts,
  type Folder,
} from "../support/connector";
import { expectGoldenTable } from "../support/golden";

// Golden rows for the connector's decisions: the transport verdict, the close
// acknowledgement, what a start refuses and records, and what may be resumed.
// Go alone answers the transport verdict and whether a launch resumes: the
// resume rows are asked of the real core, and the transport rows keep their
// recorded answers for modules/computer to replay.
// Exported functions answer directly. The start rules live inside the start
// sequence, so it runs over scripted ports with the real Settings owner on an
// in-memory store. modules/computer/domain/connector replays the same file. No
// process, tunnel, Go core, key store or provider takes part.

type Row = Readonly<{ name: string; op: string; input: object }>;

// ---- the start sequence over scripted ports

type Gate = Readonly<{
  originalStopClear: boolean;
  unresolved?: boolean;
  fence: Readonly<{ status: string; code?: string; held?: boolean }> | null;
  running?: boolean;
  repair?: boolean;
}>;
const open: Gate = { originalStopClear: true, fence: { status: "reconciled" } };

type Fault = Readonly<{
  stage: string;
  code?: string;
  classified?: boolean;
  unknown?: boolean;
  observed?: string;
  withdrawn?: boolean;
}>;

type Script = Readonly<{
  gate?: Gate;
  fault?: Fault;
  requestId?: string;
  operationId?: string;
  ids?: readonly string[];
}>;

async function run(settings: Facts, script: Script) {
  const gate = script.gate ?? open;
  const fault = script.fault;
  // The real writer over a disposable state directory, started on the row's
  // saved document.
  const root = await realpath(
    await mkdtemp(path.join(tmpdir(), "farol-verdict-")),
  );
  writeSettings(root, product(settings));
  const service = new ProductConfigurationService(
    new ProductSettingsStore({ root }),
    { now: () => NOW, id: () => uuid },
  );
  await service.initialize();
  const at = (stage: string) => fault?.stage === stage;
  const failure = () => new Error(fault?.code ?? "FIXTURE_FAILURE");
  const state = {
    cancellation: null as AbortController | null,
    ids: 0,
    opened: false,
    intentDigest: "",
  };
  const ids = script.ids ?? [
    "00000000-0000-4000-8000-000000000001",
    "00000000-0000-4000-8000-000000000002",
  ];
  const admission = new DesktopAdmission({
    chatGptReadonlyTask: () => false,
    directChatStart: () => false,
    chatGptAttachmentTask: () => false,
    workspaceEdit: () => false,
    codexAgent: () => false,
    hostCheck: () => false,
    connectorStart: () => false,
  });
  // The key's owner answers as Go does over the row's key file: an absent key
  // is recorded as missing, and an unreadable one says nothing of a key.
  service.custody = async () => {
    const absent = fault?.code === "CONNECTOR_CREDENTIAL_MISSING";
    if (at("credential") && absent)
      await service.connectorRecord("recordCredential", {
        credential: "missing",
      });
    const result = { ok: true as const, snapshot: service.snapshot() };
    return {
      result,
      answer: !at("credential")
        ? { status: "done" as const, stored: true }
        : absent
          ? { status: "done" as const, stored: false }
          : {
              status: "refused" as const,
              code: "CONNECTOR_CREDENTIAL_STORE_FAILED",
            },
    };
  };
  const ports = {
    configuration: () => service,
    secureMcpConnectorRuntime: () => ({
      hasUnresolvedEffect: () => gate.unresolved === true,
      isRunning: () => gate.running === true,
      configure: async () => {
        if (!at("configure")) return;
        throw fault!.unknown
          ? new ConnectorRuntimeEffectUnknown("FIXTURE_UNKNOWN")
          : failure();
      },
      doctor: async () => {
        if (at("doctor")) throw failure();
      },
      start: async () => {
        if (at("launch")) {
          if (fault!.withdrawn) state.cancellation!.abort();
          throw failure();
        }
        return {
          state: fault?.observed ?? "ready",
          runtimeGeneration: sha("b"),
        };
      },
    }),
    desktopGoCore: () => ({
      observeOriginalStop: async () => ({
        restricted: !gate.originalStopClear,
      }),
      openComputerConnector: async (_runtimeId: string, intent: string) => {
        state.opened = true;
        state.intentDigest = intent;
        if (at("open")) {
          if (!fault!.classified) throw failure();
          throw new ConnectorHostError(
            "unknown",
            "connector_open_unconfirmed",
            "computer.connector.open",
            script.requestId ?? "fixture-open-request",
            script.operationId ?? "fixture-open-operation",
            fault!.unknown ? "unknown" : "known",
          );
        }
        return { launchFile: "/fixture/launch.json", launchSha256: sha("a") };
      },
    }),
    summaryFenceRecovery: () => gate.fence,
    connectorStartCancellation: () => state.cancellation,
    setConnectorStartCancellation: (value: AbortController | null) => {
      state.cancellation = value;
    },
    setConnectorStartInFlight: () => undefined,
    desktopAdmission: admission,
    authorityTransitions: new AuthorityTransitionReservation(),
    buildIdentity: { buildId: BUILD },
    randomUUID: () => ids[state.ids++]!,
    directory: "/controlled/app",
    installedUpdates: {
      resources: () => ({
        directory: "/controlled/app",
        executable: "/controlled/electron",
        recheck: async () => undefined,
      }),
    },
    operationsStore: () => ({ record: () => undefined, begin: () => () => {} }),
    statePaths: () => ({ secureMcpLaunch: "/controlled/launch" }),
    configurationFailure: (error: string) => ({ ok: false, error }),
    transitionRefusal: () => ({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    }),
    stopAndConfirmComputerMcp: async () => undefined,
    computerMcpLifecycle: () => ({ prepare: async () => undefined }),
    // A selected test executable is never rebound to the bundled one.
    e2eTunnelClientExecutable: () => "/fixture/bin/tunnel-client",
    verifyTunnelClientExecutable: () => Promise.reject(new Error("unused")),
    verifySelectedTunnelClient: async () => {
      if (at("verify")) throw failure();
    },
    clearConnectorVerificationReceipt: async () => undefined,
    connectorAttemptGeneration: (
      input: Parameters<typeof attemptGeneration>[1],
    ) => attemptGeneration(BUILD, input),
  };
  const start = createConnectorStart(ports as unknown as ConnectorStartPorts);
  const result = (await start.startSecureMcpConnectorObserved(
    gate.repair === true,
  )) as { ok: boolean; error?: string };
  const snapshot = service.snapshot();
  if (snapshot.status !== "ready") throw new Error("not ready");
  await service.stopCore();
  await rm(root, { recursive: true, force: true });
  return {
    refusal: result.ok ? undefined : result.error!,
    opened: state.opened,
    intentDigest: state.intentDigest,
    after: snapshot.settings.connectors.secureMcp,
  };
}

// ---- documents a resume reads

type Restorable = Readonly<{
  settings: Facts;
  taskRoute: boolean;
  pendingEdit: boolean;
  computerReachable: "unknown" | "reachable" | "unreachable";
  computerUnknown: boolean;
}>;

function saved(
  settings: Facts,
  rest: Partial<Omit<Restorable, "settings">> = {},
): Restorable {
  return {
    settings,
    taskRoute: false,
    pendingEdit: false,
    computerReachable: "reachable",
    computerUnknown: false,
    ...rest,
  };
}

function document(value: Restorable): ProductSettings {
  const settings = product(value.settings);
  return {
    ...settings,
    computer: {
      ...settings.computer,
      // Only its presence is read.
      pendingEdit: value.pendingEdit ? ({} as never) : null,
    },
    nativeHosts: {
      ...settings.nativeHosts,
      taskRoute: value.taskRoute ? ({} as never) : null,
    },
    setup: {
      ...settings.setup,
      computer: {
        ...settings.setup.computer,
        reachable: value.computerReachable,
        outcomeUnknown: value.computerUnknown,
      },
    },
  };
}

const snapshot = (value: Restorable): ProductConfigurationSnapshot => ({
  status: "ready",
  settings: document(value),
});

const clean = {
  environment: "preview",
  buildEnvironment: "preview",
  previousRunClean: true,
} as const;

type Resume = Readonly<{
  before: Restorable;
  after: Restorable;
  beforeRecord: object;
  afterRecord: object;
  workspaceId: string;
  buildId: string;
}>;

// ---- answers

const recorded = new Map(
  (
    JSON.parse(
      readFileSync(
        new URL("../fixtures/connector-verdict-cases.json", import.meta.url),
        "utf8",
      ),
    ) as { cases: { name: string; answer: object }[] }
  ).cases.map((each) => [each.name, each.answer]),
);

async function answer(row: Row): Promise<object> {
  const input = row.input as never;
  switch (row.op) {
    case "transport":
      return recorded.get(row.name)!;
    case "acknowledge": {
      const { closed, acknowledged, original } = input as {
        closed: boolean;
        acknowledged: Parameters<typeof closureAcknowledges>[1];
        original: Parameters<typeof closureAcknowledges>[1];
      };
      return {
        acknowledged: closureAcknowledges(
          { closed, binding: acknowledged },
          original,
        ),
      };
    }
    case "recovery": {
      const { recovery } = input as { recovery: string };
      // As the supervisor asks: a settled recovery refuses nothing.
      return recovery === "settled"
        ? {}
        : { refusal: recoveryFailureCode(recovery || undefined) };
    }
    case "admit": {
      const { settings, gate } = input as { settings: Facts; gate: Gate };
      const result = await run(settings, { gate });
      if (result.opened) return {};
      return { refusal: result.refusal };
    }
    case "fault": {
      const { settings, fault } = input as { settings: Facts; fault: Fault };
      const result = await run(settings, { fault });
      return {
        ...(result.after.runtime === null
          ? {}
          : { runtime: result.after.runtime.state }),
        ...(result.after.credential === settings.connector.credential
          ? {}
          : { credential: result.after.credential }),
        ...(result.refusal === undefined ? {} : { refusal: result.refusal }),
      };
    }
    case "lostOpen": {
      const { requestId, operationId } = input as {
        requestId: string;
        operationId: string;
      };
      const result = await run(configured, {
        fault: { stage: "open", classified: true, unknown: true },
        requestId,
        operationId,
      });
      return { generation: result.after.runtime!.runtimeGeneration };
    }
    case "attempt": {
      const { buildId, ...rest } = input as Parameters<
        typeof attemptGeneration
      >[1] & { buildId: string };
      return { generation: attemptGeneration(buildId, rest) };
    }
    case "intent": {
      const { runtimeId, challenge: value } = input as {
        runtimeId: string;
        challenge: string;
      };
      const result = await run(configured, { ids: [runtimeId, value] });
      return { digest: result.intentDigest };
    }
    case "restartedApp": {
      const { settings } = input as { settings: Facts };
      const value = product(settings);
      // As the start asks: a current choice is not saved again.
      const carried = restartedConnectorAppSelection(value);
      return carried &&
        selectedConnectorApp(value.connectors.secureMcp) === null
        ? { app: carried }
        : {};
    }
    case "resume": {
      const { launch, saved: value } = input as {
        launch: typeof clean;
        saved: Restorable;
      };
      const plan = await planConnectorResume(goSettingsRules, {
        ...launch,
        buildId: checkedBuild,
        snapshot: snapshot(value),
      });
      return { resume: plan.resume };
    }
    case "order": {
      const { saved: value, buildId } = input as {
        saved: Restorable;
        buildId: string;
      };
      const order: string[] = [];
      let current = document(value);
      const status = await resumeComputerConnector(
        { ...clean, snapshot: snapshot(value), buildId },
        {
          rules: goSettingsRules,
          current: () => ({ status: "ready", settings: current }),
          mayContinue: () => true,
          // Each check writes exactly its own evidence.
          verifyWorkspace: async (id) => {
            order.push(id);
            const computer = current.computer;
            current = {
              ...current,
              revision: current.revision + 1,
              computer: {
                ...computer,
                workspaces: computer.workspaces.map((folder) =>
                  folder.workspaceId === id
                    ? {
                        ...folder,
                        accessCheck: {
                          buildId,
                          computerGeneration: computer.generation,
                          verifiedAt: NOW,
                          rootIdentity: folder.rootIdentity!,
                        },
                      }
                    : folder,
                ),
              },
              setup: {
                ...current.setup,
                computer: {
                  ...current.setup.computer,
                  verified: verification({
                    configRevision: computer.generation,
                    workspaceId: id,
                    buildId,
                  }),
                },
              },
            };
            return { ok: true };
          },
          start: async () => ({ ok: true }),
        },
      );
      expect(status).toBe("started");
      return { order };
    }
    case "refresh": {
      const value = input as Resume;
      const after = document(value.after);
      // The write lands while the folder is checked, as the product's does.
      let written = false;
      const status = await resumeComputerConnector(
        {
          ...clean,
          snapshot: {
            status: "ready",
            settings: {
              ...document(value.before),
              computer: value.beforeRecord as ProductSettings["computer"],
            },
          },
          buildId: value.buildId,
        },
        {
          current: () => ({
            status: "ready",
            settings: written
              ? {
                  ...after,
                  computer: value.afterRecord as ProductSettings["computer"],
                }
              : {
                  ...document(value.before),
                  computer: value.beforeRecord as ProductSettings["computer"],
                },
          }),
          rules: goSettingsRules,
          mayContinue: () => true,
          verifyWorkspace: async (id) => {
            expect(id).toBe(value.workspaceId);
            written = true;
            return { ok: true };
          },
          start: async () => ({ ok: true }),
        },
      );
      expect(["started", "verification-refused"]).toContain(status);
      return { own: status === "started" };
    }
    case "drain": {
      const value = input as {
        wasRunning: boolean;
        before: Restorable;
        stopped: Restorable;
        current: Restorable;
      };
      let resumed = false;
      const recovery = createUpdateAbortConnectorRecovery({
        before: snapshot(value.before),
        wasRunning: value.wasRunning,
        current: () => snapshot(value.current),
        releaseAdmission: async () => undefined,
        resumeConnector: async () => {
          resumed = true;
        },
      });
      recovery.recordDrained(snapshot(value.stopped));
      await recovery.release();
      return { resumes: resumed };
    }
    default:
      throw new Error(row.op);
  }
}

// ---- rows

const cases: Row[] = [];
function row(name: string, op: string, input: object) {
  cases.push({ name, op, input });
}

for (const [name, terminal] of [
  ["nothing seen", null],
  ["running", { state: "running", runtimeGeneration: RUNTIME }],
  ["exited", { state: "exited", runtimeGeneration: RUNTIME }],
  ["unknown", { state: "outcome_unknown", runtimeGeneration: RUNTIME }],
  ["exited elsewhere", { state: "exited", runtimeGeneration: sha("9") }],
  ["running elsewhere", { state: "running", runtimeGeneration: sha("9") }],
] as const)
  for (const healthy of [true, false])
    row(`transport: ${name}, healthy ${healthy}`, "transport", {
      terminal,
      runtimeGeneration: RUNTIME,
      healthy,
    });

const binding = {
  buildId: BUILD,
  profileId: "profile",
  backendGeneration: "backend",
  runtimeId: "runtime",
  connectorGeneration: "9",
};
const acknowledge = (name: string, closed: boolean, change: object = {}) =>
  row(`acknowledge: ${name}`, "acknowledge", {
    closed,
    acknowledged: { ...binding, ...change },
    original: binding,
  });
acknowledge("the original", true);
acknowledge("not closed", false);
for (const field of Object.keys(binding))
  acknowledge(`another ${field}`, true, { [field]: "other" });

for (const recovery of [
  "settled",
  "pending_operation",
  "operation_unknown",
  "authority_unknown",
  "unavailable",
  "",
  "later_word",
])
  row(`recovery: ${recovery || "absent"}`, "recovery", { recovery });

const admit = (name: string, settings: Facts, gate: Partial<Gate> = {}) =>
  row(`admit: ${name}`, "admit", { settings, gate: { ...open, ...gate } });
const flagged = facts(configured, { connect: { outcomeUnknown: true } });
const unknown = facts(ready, {
  connector: { runtime: unknownRuntime() },
  connect: { outcomeUnknown: true },
});
const pending = facts(challenged, {
  connector: { appVerificationPending: true },
  connect: { outcomeUnknown: true },
});
const keyless = facts(configured, { connector: { credential: "missing" } });
admit("configured", configured);
admit("original stop", configured, { originalStopClear: false });
admit("original stop before unknown", unknown, {
  originalStopClear: false,
  unresolved: true,
});
admit("unresolved effect", configured, { unresolved: true });
admit("unknown flag", flagged);
admit("unknown process", unknown);
admit("pending app check", pending);
admit("no fence record", configured, { fence: null });
admit("unreconciled fence not held", configured, {
  fence: { status: "kept", code: "EXECUTION_FENCE_UNRECONCILED", held: false },
});
admit("unreconciled fence held", configured, {
  fence: { status: "kept", code: "EXECUTION_FENCE_UNRECONCILED", held: true },
});
admit("another kept fence", configured, {
  fence: { status: "kept", code: "EXECUTION_FENCE_OTHER", held: false },
});
admit("already running", configured, { running: true });
admit("repair while running", configured, { running: true, repair: true });
// The first check refuses before anything is stopped; the later one repeats it.
admit("unknown flag before fence", flagged, { fence: null });
admit("unknown flag before running", flagged, { running: true });
admit("unresolved before fence", configured, {
  unresolved: true,
  fence: null,
});
admit("fence before running", configured, { fence: null, running: true });
admit(
  "no tunnel client",
  facts(configured, { connector: { tunnelClient: null } }),
);
admit("no tunnel", facts(configured, { connector: { tunnelId: null } }));
admit("no key", keyless);
admit("nothing configured", empty);
admit("running without a key", keyless, { running: true });

const fault = (name: string, value: Fault) =>
  row(`fault: ${name}`, "fault", { settings: configured, fault: value });
fault("stale client", {
  stage: "verify",
  code: "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE",
});
fault("unsafe client", {
  stage: "verify",
  code: "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
});
fault("unreadable client", { stage: "verify", code: "EACCES" });
fault("missing key", {
  stage: "credential",
  code: "CONNECTOR_CREDENTIAL_MISSING",
});
fault("key store failure", {
  stage: "credential",
  code: "CONNECTOR_CREDENTIAL_UNSAFE",
});
fault("lost open reply", { stage: "open", classified: true, unknown: true });
fault("refused open", { stage: "open", classified: true });
fault("no launch file", {
  stage: "open",
  code: "COMPUTER_MCP_GO_LAUNCH_UNAVAILABLE",
});
fault("open without folders", {
  stage: "open",
  code: "SECURE_MCP_WORKSPACE_REQUIRED",
});
fault("open over the folder limit", {
  stage: "open",
  code: "SECURE_MCP_WORKSPACE_LIMIT",
});
fault("open failed", { stage: "open", code: "FIXTURE_FAILURE" });
fault("configure failed", { stage: "configure" });
fault("configure effect unknown", { stage: "configure", unknown: true });
fault("doctor failed", { stage: "doctor" });
fault("launch failed", { stage: "launch" });
fault("launch withdrawn", { stage: "launch", withdrawn: true });
for (const observed of ["ready", "unreachable", "outcome_unknown"])
  fault(`observed ${observed}`, { stage: "observed", observed });

row("lost open: identities", "lostOpen", {
  requestId: "request-1",
  operationId: "operation-1",
});
row("lost open: joined identities stay apart", "lostOpen", {
  requestId: "request-1o",
  operationId: "peration-1",
});
for (const phase of ["configure", "doctor", "start"])
  row(`attempt: ${phase}`, "attempt", {
    connectorGeneration: 2,
    computerGeneration: 1,
    buildId: BUILD,
    launchContractSha256: sha("a"),
    phase,
  });
row("attempt: large generations", "attempt", {
  connectorGeneration: 9007199254740991,
  computerGeneration: 1234567,
  buildId: BUILD,
  launchContractSha256: sha("a"),
  phase: "start",
});
const intentId = "00000000-0000-4000-8000-000000000001";
const intentChallenge = "00000000-0000-4000-8000-000000000002";
row("intent: compact JSON in field order", "intent", {
  buildId: BUILD,
  runtimeId: intentId,
  computerGeneration: 1,
  connectorGeneration: 2,
  challengeSha256: createHash("sha256").update(intentChallenge).digest("hex"),
  challenge: intentChallenge,
});

const chosen = facts(configured, {
  connector: {
    chatgptApp: { ...app, connectorGeneration: 1 },
    runtime: runtime(),
  },
});
const restarted = (name: string, ...changes: Change[]) =>
  row(`app: ${name}`, "restartedApp", { settings: facts(chosen, ...changes) });
restarted("carried into the new generation");
restarted("already current", { connector: { chatgptApp: app } });
restarted("from a later generation", {
  connector: { chatgptApp: { ...app, connectorGeneration: 3 } },
});
restarted("no choice", { connector: { chatgptApp: null } });
restarted("another tunnel", {
  connector: { chatgptApp: { ...app, tunnelId: "tunnel-2" } },
});
restarted("pending app check", {
  connector: { appVerificationPending: true },
});
restarted("unknown flag", { connect: { outcomeUnknown: true } });
restarted("no runtime", { connector: { runtime: null } });
restarted("unreachable", {
  connector: { runtime: runtime({ state: "unreachable" }) },
});
restarted("older connector runtime", {
  connector: { runtime: runtime({ connectorGeneration: 1 }) },
});
restarted("Computer moved", { computer: { generation: 2 } });

// Resume. `checkedBuild` is the build of the last folder check.
const checkedBuild = sha("7");
const newBuild = sha("8");
const identity = { device: "1", inode: "2" };
const accessCheck = (change: object = {}) => ({
  buildId: checkedBuild,
  computerGeneration: 1,
  verifiedAt: EARLIER,
  rootIdentity: identity,
  ...change,
});
const folder: Folder = {
  workspaceId,
  rootIdentity: identity,
  accessCheck: accessCheck(),
};
const check = (change: object = {}) =>
  verification({
    configRevision: 1,
    workspaceId,
    buildId: checkedBuild,
    ...change,
  });
const withFolder = facts(attached, {
  computer: { workspaces: [folder], verified: check() },
});
const drainedConnect: Change = {
  connector: { runtime: runtime({ state: "unreachable" }) },
  connect: { unavailable: "CONNECTOR_UPDATE_DRAINED" },
};

const resume = (name: string, value: Restorable, launch: object = {}) =>
  row(`resume: ${name}`, "resume", {
    launch: { ...clean, ...launch },
    saved: value,
  });
resume("ready without folders", saved(ready));
resume("ready with a folder", saved(withFolder));
resume(
  "ready, Computer step not reached",
  saved(ready, {
    computerReachable: "unknown",
  }),
);
resume("drained for an update", saved(facts(withFolder, drainedConnect)));
resume(
  "unreachable otherwise",
  saved(
    facts(ready, {
      connector: { runtime: runtime({ state: "unreachable" }) },
    }),
  ),
);
resume(
  "drain reason over an unknown process",
  saved(
    facts(ready, drainedConnect, {
      connector: { runtime: unknownRuntime() },
    }),
  ),
);
resume("another build environment", saved(ready), { environment: "dev" });
resume("unclean previous run", saved(ready), { previousRunClean: false });
resume("task route", saved(ready, { taskRoute: true }));
resume("pending edit", saved(ready, { pendingEdit: true }));
resume("unknown Computer", saved(ready, { computerUnknown: true }));
resume(
  "unknown flag",
  saved(facts(ready, { connect: { outcomeUnknown: true } })),
);
resume(
  "pending app check",
  saved(
    facts(ready, {
      connector: { appVerificationPending: true },
      connect: { outcomeUnknown: true },
    }),
  ),
);
resume("stopped", saved(configured));
resume(
  "key missing",
  saved(facts(ready, { connector: { credential: "missing" } })),
);
resume("no tunnel", saved(facts(ready, { connector: { tunnelId: null } })));
resume("no client", saved(facts(ready, { connector: { tunnelClient: null } })));
resume(
  "older connector runtime",
  saved(
    facts(ready, {
      connector: { runtime: runtime({ connectorGeneration: 1 }) },
    }),
  ),
);
resume("Computer moved", saved(facts(ready, { computer: { generation: 2 } })));
resume(
  "folder unreachable",
  saved(withFolder, {
    computerReachable: "unreachable",
  }),
);
for (const [name, verified] of [
  ["unverified", null],
  ["stale check", check({ configRevision: 2 })],
  ["check without a folder", check({ workspaceId: null })],
  ["check of another folder", check({ workspaceId: otherWorkspaceId })],
] as const)
  resume(
    `folder ${name}`,
    saved(facts(withFolder, { computer: { verified } })),
  );
resume(
  "folder without identity",
  saved(
    facts(withFolder, {
      computer: { workspaces: [{ workspaceId, rootIdentity: null }] },
    }),
  ),
);

const thirdId = "52345678-1234-4234-8234-123456789abc";
const several = facts(withFolder, {
  computer: {
    workspaces: [
      folder,
      {
        workspaceId: otherWorkspaceId,
        rootIdentity: { device: "1", inode: "3" },
      },
      { workspaceId: thirdId, rootIdentity: null },
    ],
  },
});
const order = (name: string, value: Facts, buildId: string) =>
  row(`order: ${name}`, "order", { saved: saved(value), buildId });
order("same build", several, checkedBuild);
order("new build, selected folder last", several, newBuild);
order("new build, one folder", withFolder, newBuild);
order("no folders", ready, newBuild);

// The resume's own write: a check under a new build.
const checkedNow = accessCheck({ buildId: newBuild });
const own = facts(withFolder, {
  revision: withFolder.revision + 1,
  computer: {
    workspaces: [{ ...folder, accessCheck: checkedNow }],
    verified: check({ buildId: newBuild }),
  },
});
// The same write when the check moved effective authority.
const advanced = facts(own, {
  computer: {
    generation: 2,
    workspaces: [
      { ...folder, accessCheck: { ...checkedNow, computerGeneration: 2 } },
    ],
    verified: check({ buildId: newBuild, configRevision: 2 }),
  },
  connector: {
    generation: 3,
    runtime: null,
    challenge: null,
    attachment: null,
  },
  connect: { reachable: "unknown", verified: null, unavailable: null },
});

type Refreshed = Readonly<{
  before?: Facts;
  after?: Facts;
  saved?: Partial<Omit<Restorable, "settings">>;
  record?: (computer: Record<string, unknown>) => Record<string, unknown>;
}>;
function refresh(name: string, value: Refreshed = {}) {
  const before = saved(value.before ?? withFolder);
  const after = saved(value.after ?? own, value.saved);
  const record = document(after).computer as Record<string, unknown>;
  row(`refresh: ${name}`, "refresh", {
    before,
    beforeRecord: document(before).computer,
    after,
    afterRecord: value.record ? value.record(record) : record,
    workspaceId,
    buildId: newBuild,
  });
}
const folders = (computer: Record<string, unknown>) =>
  computer.workspaces as Record<string, unknown>[];
refresh("own write");
refresh("own write that advanced the generations", { after: advanced });
// The same write over a runtime Farol drained, which moves with it.
const owedBefore = facts(withFolder, {
  ...drainedConnect,
  connector: {
    ...drainedConnect.connector,
    challenge: null,
    attachment: null,
  },
});
const owedAfter = (moved: object = {}) =>
  facts(own, {
    computer: advanced.computer,
    connector: {
      runtime: runtime({ state: "unreachable", computerGeneration: 2 }),
      challenge: null,
      attachment: null,
      ...moved,
    },
    connect: drainedConnect.connect!,
  });
refresh("a drained runtime moved with its own write", {
  before: owedBefore,
  after: owedAfter(),
});
refresh("a drained runtime came back ready", {
  before: owedBefore,
  after: owedAfter({ runtime: runtime({ computerGeneration: 2 }) }),
});
refresh("a drained runtime moved the connector too", {
  before: owedBefore,
  after: owedAfter({ generation: 3 }),
});
refresh("advanced without a runtime to withdraw", {
  before: facts(withFolder, {
    connector: { runtime: drainedConnect.connector!.runtime! },
    connect: { unavailable: "CONNECTOR_UPDATE_DRAINED" },
  }),
  after: facts(advanced, { connector: { generation: 3 } }),
});
refresh("a second write", {
  after: facts(own, { revision: withFolder.revision + 2 }),
});
refresh("no write", { after: facts(own, { revision: withFolder.revision }) });
refresh("two generations", {
  after: facts(advanced, {
    computer: {
      generation: 3,
      workspaces: [
        { ...folder, accessCheck: { ...checkedNow, computerGeneration: 3 } },
      ],
      verified: check({ buildId: newBuild, configRevision: 3 }),
    },
  }),
});
refresh("a task route appeared", { saved: { taskRoute: true } });
refresh("an edit appeared", { saved: { pendingEdit: true } });
refresh("unknown Computer", { saved: { computerUnknown: true } });
refresh("folder not reachable", { saved: { computerReachable: "unknown" } });
refresh("unknown flag", {
  after: facts(own, { connect: { outcomeUnknown: true } }),
});
refresh("unknown process", {
  after: facts(own, { connector: { runtime: unknownRuntime() } }),
});
for (const [name, verified] of [
  ["no check", null],
  [
    "another folder",
    check({ buildId: newBuild, workspaceId: otherWorkspaceId }),
  ],
  ["no folder", check({ buildId: newBuild, workspaceId: null })],
  ["the old build", check()],
  ["an older generation", check({ buildId: newBuild, configRevision: 2 })],
] as const)
  refresh(`verification of ${name}`, {
    after: facts(own, { computer: { verified } }),
  });
for (const [name, workspaces] of [
  ["without its check", [{ workspaceId, rootIdentity: identity }]],
  ["checked by the old build", [folder]],
  [
    "checked at another generation",
    [{ ...folder, accessCheck: { ...checkedNow, computerGeneration: 2 } }],
  ],
  [
    "checked on another device",
    [
      {
        ...folder,
        accessCheck: {
          ...checkedNow,
          rootIdentity: { device: "9", inode: "2" },
        },
      },
    ],
  ],
  ["gone", []],
] as const)
  refresh(`folder ${name}`, {
    after: facts(own, { computer: { workspaces } }),
  });
refresh("a folder gained write access", {
  record: (computer) => ({
    ...computer,
    workspaces: folders(computer).map((each) => ({
      ...each,
      access: "write",
    })),
  }),
});
refresh("an exclusion was removed", {
  record: (computer) => ({
    ...computer,
    workspaces: folders(computer).map((each) => ({
      ...each,
      excludedPaths: ["/fixture/workspaces/0/private"],
    })),
  }),
});
refresh("commands changed", {
  record: (computer) => ({ ...computer, commands: "workspace" }),
});
refresh("renamed", {
  record: (computer) => ({ ...computer, name: "Other Mac" }),
});
refresh("file policy appeared", {
  record: (computer) => ({ ...computer, filePolicy: "approved-roots-v1" }),
});
for (const [name, connector] of [
  ["another tunnel", { tunnelId: "tunnel-2" }],
  ["another client", { tunnelClient: null }],
  ["key gone", { credential: "missing" as const }],
  ["app chosen", { chatgptApp: app }],
  ["app check mark", { appVerificationPending: false }],
] as const)
  refresh(`connector: ${name}`, { after: facts(own, { connector }) });
refresh("the proof was dropped", {
  after: facts(own, { connector: { lastVerifiedAttachment: null } }),
});
refresh("a legacy live proof was kept", {
  before: facts(withFolder, { connector: { lastVerifiedAttachment: null } }),
  after: facts(advanced, {
    connector: { lastVerifiedAttachment: attachment() },
  }),
});
refresh("a proof appeared from nowhere", {
  before: facts(withFolder, {
    connector: { attachment: null, lastVerifiedAttachment: null },
  }),
  after: facts(advanced, {
    connector: { lastVerifiedAttachment: attachment() },
  }),
});
refresh("generation moved without authority", {
  after: facts(own, { connector: { generation: 3 } }),
});
refresh("runtime changed without authority", {
  after: facts(own, {
    connector: { runtime: runtime({ observedAt: NOW }) },
  }),
});
refresh("challenge appeared without authority", {
  after: facts(own, { connector: { challenge: challenge() } }),
});
refresh("attachment dropped without authority", {
  after: facts(own, { connector: { attachment: null } }),
});
refresh("advanced but the runtime stayed", {
  after: facts(advanced, { connector: { runtime: runtime() } }),
});
refresh("advanced but the challenge stayed", {
  after: facts(advanced, { connector: { challenge: challenge() } }),
});
refresh("advanced but the attachment stayed", {
  after: facts(advanced, { connector: { attachment: attachment() } }),
});
refresh("advanced without the connector generation", {
  after: facts(advanced, { connector: { generation: 2 } }),
});
for (const [name, connect] of [
  ["not configured", { configured: false }],
  ["still reachable", { reachable: "reachable" as const }],
  ["still verified", { verified: verification() }],
  ["left unavailable", { unavailable: "CONNECTOR_UPDATE_DRAINED" }],
] as const)
  refresh(`advanced, connect ${name}`, {
    after: facts(advanced, { connect }),
  });

// Update drain.
const stopped = facts(withFolder, drainedConnect, {
  revision: withFolder.revision + 1,
  connector: { challenge: null, attachment: null },
  connect: { reachable: "unknown", verified: null },
});
type Drained = Readonly<{
  wasRunning?: boolean;
  before?: Restorable;
  stopped?: Restorable;
  current?: Restorable;
}>;
function drain(name: string, value: Drained = {}) {
  const published = value.stopped ?? saved(stopped);
  row(`drain: ${name}`, "drain", {
    wasRunning: value.wasRunning ?? true,
    before: value.before ?? saved(withFolder),
    stopped: published,
    current: value.current ?? published,
  });
}
drain("restores the drained connector");
drain("was not running", { wasRunning: false });
drain("unknown flag before", {
  before: saved(facts(withFolder, { connect: { outcomeUnknown: true } })),
});
drain("unknown Computer before", {
  before: saved(withFolder, { computerUnknown: true }),
});
drain("edit pending before", {
  before: saved(withFolder, { pendingEdit: true }),
});
drain("not ready before", {
  before: saved(facts(withFolder, drainedConnect)),
});
drain("no runtime before", {
  before: saved(facts(withFolder, { connector: { runtime: null } })),
});
drain("stale runtime before", {
  before: saved(
    facts(withFolder, {
      connector: { runtime: runtime({ connectorGeneration: 1 }) },
    }),
  ),
});
drain("stale Computer before", {
  before: saved(facts(withFolder, { computer: { generation: 2 } })),
});
drain("another write first", {
  stopped: saved(facts(stopped, { revision: stopped.revision + 1 })),
});
drain("no drain reason", {
  stopped: saved(facts(stopped, { connect: { unavailable: null } })),
});
for (const [name, change] of [
  ["not unreachable", { state: "ready" }],
  ["another runtime", { runtimeGeneration: sha("9") }],
  ["another build", { buildId: sha("9") }],
  ["another connector generation", { connectorGeneration: 3 }],
  ["another Computer generation", { computerGeneration: 2 }],
] as const)
  drain(`stopped with ${name}`, {
    stopped: saved(
      facts(stopped, {
        connector: {
          runtime: runtime({ state: "unreachable", ...change }),
        },
      }),
    ),
  });
drain("a later write wins", {
  current: saved(facts(stopped, { revision: stopped.revision + 1 })),
});
for (const [name, change] of [
  ["unknown flag now", { connect: { outcomeUnknown: true } }],
  ["drain reason gone", { connect: { unavailable: null } }],
  ["stopped now", { connector: { runtime: null } }],
  [
    "another runtime now",
    {
      connector: {
        runtime: runtime({ state: "unreachable", runtimeGeneration: sha("9") }),
      },
    },
  ],
  ["connector moved now", { connector: { generation: 3 } }],
  ["Computer moved now", { computer: { generation: 2 } }],
] as const)
  drain(name, { current: saved(facts(stopped, change)) });
drain("unknown Computer now", {
  current: saved(stopped, { computerUnknown: true }),
});

describe("connector verdict cases", () => {
  it("answers every row as the product does", async () => {
    const answered = [];
    for (const each of cases)
      answered.push({ ...each, answer: await answer(each) });
    expectGoldenTable(
      "connector-verdict-cases",
      "farol.connector-verdict-cases/1",
      answered,
    );
  });

  // A new refusal or verdict in these owners must get a row and a Go rule.
  it("knows every code and verdict they name", () => {
    const source = (file: string) =>
      readFileSync(
        new URL(`../../apps/desktop/connector/${file}`, import.meta.url),
        "utf8",
      );
    const codes = (file: string) =>
      [
        ...new Set(
          [...source(file).matchAll(/"([A-Z]+(?:_[A-Z0-9]+)+_?)"/gu)].map(
            (match) => match[1],
          ),
        ),
      ].sort();
    expect(codes("start.ts")).toEqual([
      "AUTHORITY_CHANGE_IN_PROGRESS",
      "COMPUTER_MCP_",
      "COMPUTER_MCP_GO_LAUNCH_UNAVAILABLE",
      "CONNECTOR_ADMISSION_WITHDRAWN",
      "CONNECTOR_ALREADY_RUNNING",
      "CONNECTOR_CONFIGURE_FAILED",
      "CONNECTOR_CREDENTIAL_REQUIRED",
      "CONNECTOR_CREDENTIAL_STORE_FAILED",
      "CONNECTOR_DOCTOR_FAILED",
      "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
      "CONNECTOR_RUNTIME_UNREACHABLE",
      "CONNECTOR_START_FAILED",
      "CONNECTOR_STOP_UNCONFIRMED",
      "CONNECTOR_WORKSPACE_LIMIT",
      "CONNECTOR_WORKSPACE_REQUIRED",
      "SECURE_MCP_WORKSPACE_LIMIT",
      "SECURE_MCP_WORKSPACE_REQUIRED",
      "SETTINGS_UNAVAILABLE",
      "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE",
      "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
    ]);
    expect(codes("recovery.ts")).toEqual([
      "CONNECTOR_RECOVERY_AUTHORITY_UNAVAILABLE",
      "CONNECTOR_RECOVERY_PENDING_OPERATION",
      "CONNECTOR_RECOVERY_UNAVAILABLE",
      "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    ]);
    expect(codes("resumption.ts")).toEqual(["CONNECTOR_UPDATE_DRAINED"]);
  });
});
