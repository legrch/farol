// The resume Farol runs by itself as the desktop does it today, recorded as
// golden rows that Go replays (`tests/integration/resume`): every step must ask
// the same owners in the same order, answer the same outcome, show the same
// folder check and leave the same settings facts. The real resume, file mark,
// quiet drain and called-off update run over one scripted world: the folder
// check, the connector, the folder measurement and the timers are fakes, and
// the drained record is Go's own stop rule. No process, tunnel, account or
// provider takes part.
import { describe, it } from "vitest";

import {
  settingsCommand,
  settingsFacts,
} from "../../apps/desktop/configuration/policy";
import {
  createMarkRecheck,
  type MarkRecheckPorts,
} from "../../apps/desktop/configuration/recheck";
import { startConnectorResume } from "../../apps/desktop/connector/resume";
import {
  createUpdateAbortConnectorRecovery,
  isOwnVerificationRefresh,
} from "../../apps/desktop/connector/resumption";
import { DesktopAdmission } from "../../apps/desktop/host/admission";
import { AuthorityTransitionReservation } from "../../apps/desktop/host/transition";
import {
  ProductSettingsSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationSnapshot,
  type ProductSettings,
} from "../../src/pkg/product-settings/contract";
import { expectGoldenTable } from "../support/golden";
import { withStopRecord } from "../support/recorders";
import { goSettingsRules } from "../support/rules";

const BUILD = "a".repeat(64);
const OLD_BUILD = "d".repeat(64);
const RUNTIME = "c".repeat(64);
const AT = "2026-10-01T01:00:00.000Z";
const WRITTEN = "00000000-0000-4000-8000-000000000002";
const OTHER = "00000000-0000-4000-8000-000000000003";
const IDENTITY = { device: "5", inode: "98" };

const short = (id: string) => (id === WRITTEN ? "written" : "other");

function access(computerGeneration: number, buildId = BUILD) {
  return {
    buildId,
    computerGeneration,
    verifiedAt: AT,
    rootIdentity: IDENTITY,
  };
}

function witness(workspaceId = WRITTEN, buildId = BUILD) {
  return {
    profile: "preview",
    configRevision: 7,
    workspaceId,
    runtimeGeneration: RUNTIME,
    buildId,
    protocol: "workspace/v1",
    verifiedAt: AT,
  };
}

function ready(): ProductSettings {
  const step = {
    visited: true,
    skipped: false,
    configured: true,
    reachable: "reachable",
    verified: null,
    needsAction: null,
    unavailable: null,
    outcomeUnknown: false,
  };
  const folder = (workspaceId: string, label: string) => ({
    workspaceId,
    root: `/approved/${label}`,
    label,
    access: "write",
    excludedPaths: [],
    rootIdentity: IDENTITY,
    accessCheck: access(7),
  });
  return ProductSettingsSchema.parse({
    schema: 1,
    revision: 9,
    general: {
      openAtLaunch: "browser",
      sidebarDefault: "full",
      activityDetail: "summary",
    },
    computer: {
      computerId: "00000000-0000-4000-8000-000000000001",
      generation: 7,
      name: "Fixture Mac",
      commands: "verification",
      workspaces: [folder(OTHER, "other"), folder(WRITTEN, "written")],
    },
    setup: {
      chatgpt: step,
      connect: step,
      hosts: step,
      verify: step,
      computer: { ...step, verified: witness() },
    },
    connectors: {
      secureMcp: {
        generation: 3,
        profile: "farol",
        credential: "stored",
        tunnelId: "tunnel_fixture",
        tunnelClient: {
          executablePath: "/selected/tunnel-client",
          executableSha256: "b".repeat(64),
          version: "1.0.0",
          protocol: "openai-tunnel-client/v1",
          verifiedAt: AT,
        },
        runtime: {
          state: "ready",
          connectorGeneration: 3,
          computerGeneration: 7,
          runtimeGeneration: RUNTIME,
          buildId: BUILD,
          observedAt: AT,
        },
        attachment: null,
      },
    },
  });
}

// Each change is also made by the Go replay, under the same name.
function mark(s: ProductSettings): void {
  s.revision++;
  s.setup.computer = {
    ...s.setup.computer,
    reachable: "unknown",
    verified: null,
    needsAction: "Farol is checking folder access.",
    outcomeUnknown: true,
  };
}

const folderOf = (s: ProductSettings, id: string) =>
  s.computer.workspaces.find((folder) => folder.workspaceId === id)!;

const variants = {
  ready: (_: ProductSettings) => {},
  marked: mark,
  older: (s: ProductSettings) => {
    s.setup.computer.verified!.buildId = OLD_BUILD;
    for (const folder of s.computer.workspaces)
      folder.accessCheck = access(7, OLD_BUILD);
  },
  markedOlderOther: (s: ProductSettings) => {
    mark(s);
    folderOf(s, WRITTEN).accessCheck = access(7, OLD_BUILD);
  },
  stopped: (s: ProductSettings) => {
    s.connectors.secureMcp.runtime = null;
  },
  markedStopped: (s: ProductSettings) => {
    mark(s);
    s.connectors.secureMcp.runtime = null;
  },
  markedUncertain: (s: ProductSettings) => {
    mark(s);
    s.connectors.secureMcp.runtime!.state = "outcome_unknown";
  },
  markedUnbound: (s: ProductSettings) => {
    mark(s);
    for (const folder of s.computer.workspaces) delete folder.rootIdentity;
  },
  edited: (s: ProductSettings) => {
    mark(s);
    s.computer.pendingEdit = {
      operationId: "00000000-0000-4000-8000-0000000000ee",
      workspaceId: WRITTEN,
      relativePath: "notes/a.txt",
      computerGeneration: 7,
      submittedAt: AT,
    } as never;
  },
  markedUnchecked: (s: ProductSettings) => {
    mark(s);
    for (const folder of s.computer.workspaces) delete folder.accessCheck;
  },
} as const;

type Facts = Partial<{
  running: boolean;
  unresolved: boolean;
  starting: boolean;
  closed: boolean;
  agent: boolean;
  editing: boolean;
  task: boolean;
  slot: boolean;
  authority: boolean;
  measured: typeof IDENTITY | null;
}>;

type During = Readonly<{
  // "verify", "start", "stop" or "measure", and which call of it, from 1.
  on: string;
  call: number;
  // "owner-stop", "noop-stop", or facts that change.
  act: "owner-stop" | "noop-stop" | Facts;
}>;

type Script = Readonly<{
  document: keyof typeof variants;
  facts?: Facts;
  // One answer per call; the last one repeats.
  verify?: ("passed" | "failed" | "moved" | "second-write" | "lost")[];
  start?: ("started" | "refused" | "unknown")[];
  stop?: ("ok" | "unconfirmed")[];
  record?: ("ok" | "unsaved")[];
  withdraw?: ("ok" | "unsaved")[];
  during?: During[];
}>;

type Step =
  | Readonly<{
      do: "launch";
      settled?: boolean;
      clean?: boolean;
      environment?: "dev";
    }>
  | Readonly<{
      do: "command";
      write?: "mark" | "edit" | "acknowledge" | "end-mark" | "check";
    }>
  | Readonly<{ do: "stop" | "supersede" | "fire" | "restart" }>
  | Readonly<{ do: "set"; facts: Facts }>;

type Observed = Readonly<{
  log: string[];
  outcome?: string;
  view?: string | null;
  settings: ReturnType<typeof settingsSeen>;
}>;

function settingsSeen(s: ProductSettings) {
  return {
    revision: s.revision,
    marked: s.setup.computer.outcomeUnknown,
    runtime: s.connectors.secureMcp.runtime?.state ?? null,
    unavailable: s.setup.connect.unavailable,
    checked: s.computer.workspaces
      .filter((folder) => folder.accessCheck)
      .map((folder) => short(folder.workspaceId)),
  };
}

async function play(script: Script, steps: readonly Step[]) {
  let settings = ready();
  variants[script.document](settings);
  const initial = structuredClone(settings);
  const facts: Required<Facts> = {
    running: false,
    unresolved: false,
    starting: false,
    closed: false,
    agent: false,
    editing: false,
    task: false,
    slot: false,
    authority: false,
    measured: IDENTITY,
    ...script.facts,
  };
  let log: string[] = [];
  let asking = 0;
  const calls: Record<string, number> = {};
  const count = (on: string) => (calls[on] = (calls[on] ?? 0) + 1);
  const answer = <T>(list: readonly T[] | undefined, call: number, or: T) =>
    list?.[call - 1] ?? list?.at(-1) ?? or;
  const timers: { work: () => void; live: boolean }[] = [];

  const snapshot = (): ProductConfigurationSnapshot => ({
    status: "ready",
    settings: structuredClone(settings),
  });
  const transitions = new AuthorityTransitionReservation();
  const admission = new DesktopAdmission({
    chatGptReadonlyTask: () => false,
    directChatStart: () => false,
    chatGptAttachmentTask: () => false,
    workspaceEdit: () => false,
    codexAgent: () => false,
    hostCheck: () => false,
    connectorStart: () => false,
  });
  let starting: (() => void) | null = null;
  let recheck: ReturnType<typeof createMarkRecheck>;
  let cancelled = false;
  let stops: Promise<unknown> = Promise.resolve();

  // The owner's own Stop, as the ordinary command leaves the settings.
  const ownerStop = (noop: boolean) =>
    recheck.around({ kind: "connector.stop" }, async () => {
      if (!noop) {
        facts.running = false;
        settings.revision++;
        settings.setup.connect.unavailable = null;
        settings.connectors.secureMcp.runtime = null;
      }
      return { ok: true, snapshot: snapshot() };
    });
  function during(on: string, call: number): void {
    for (const hook of script.during ?? []) {
      if (hook.on !== on || hook.call !== call) continue;
      if (typeof hook.act === "string") {
        cancelled = true;
        stops = ownerStop(hook.act === "noop-stop");
      } else Object.assign(facts, hook.act);
    }
  }

  // Every question to Go is counted, so that the flush below waits for it.
  const ask: typeof goSettingsRules = async (...question) => {
    asking++;
    try {
      return await goSettingsRules(...question);
    } finally {
      asking--;
    }
  };

  async function drained(): Promise<boolean> {
    const ruling = await ask(
      settings.revision,
      settingsFacts(settings),
      settingsCommand({
        kind: "publishStop",
        now: AT,
        input: { purpose: "update" },
      }),
    );
    if (ruling.status !== "answered") return false;
    settings = ProductSettingsSchema.parse(
      withStopRecord(settings, ruling.patch),
    );
    return true;
  }

  async function verify(
    command: Extract<
      ProductConfigurationCommand,
      { kind: "computer.verify-workspace" }
    >,
  ) {
    const call = count("verify");
    log.push(
      `verify:${short(command.workspaceId)} revision=${command.expectedRevision ?? "-"} confirms=${
        command.confirms
          ? `${command.confirms.rootIdentity.device}:${command.confirms.rootIdentity.inode}`
          : "-"
      }`,
    );
    const reply = answer(script.verify, call, "passed" as const);
    during("verify", call);
    await Promise.resolve();
    if (reply === "lost") throw new Error("COMPUTER_UNAVAILABLE");
    if (reply === "moved") settings.revision++;
    if (
      command.expectedRevision !== undefined &&
      command.expectedRevision !== settings.revision
    )
      return { ok: false, error: "AUTHORITY_CHANGE_IN_PROGRESS" };
    if (reply === "failed") return { ok: false, error: "WORKSPACE_DENIED" };
    settings.revision++;
    if (reply === "second-write") settings.revision++;
    const id = command.workspaceId;
    folderOf(settings, id).accessCheck = access(7);
    settings.setup.computer = {
      ...settings.setup.computer,
      reachable: "reachable",
      verified: witness(id),
      needsAction: null,
      outcomeUnknown: false,
    };
    return { ok: true };
  }

  const ports: MarkRecheckPorts = {
    takeUnconfirmedCheck: () => false,
    refreshSettings: async () => {},
    configuration: () => ({
      snapshot,
      recordSecureMcpDrained: (async () => {
        const call = count("record");
        log.push("record-drained");
        if (answer(script.record, call, "ok" as const) !== "ok")
          return { ok: false };
        return { ok: await drained() };
      }) as never,
      recordFolderAccessCheck: (async (id: string) => {
        const call = count("withdraw");
        log.push(`withdraw:${short(id)}`);
        if (answer(script.withdraw, call, "ok" as const) !== "ok")
          return { ok: false };
        settings.revision++;
        delete folderOf(settings, id).accessCheck;
        return { ok: true };
      }) as never,
    }),
    buildId: () => BUILD,
    desktopAdmission: {
      closed: () => facts.closed,
      occupied: (kind) =>
        (kind === "connector-task" && facts.slot) ||
        (kind === "workspace-mutation" && facts.editing) ||
        (kind === "chatgpt-task" && facts.task) ||
        admission.occupied(kind),
      acquire: (kind) => {
        if (facts.closed || (kind === "connector-task" && facts.slot))
          return null;
        const held = admission.acquire(kind);
        if (!held) return null;
        log.push("hold:slot");
        return {
          release: () => {
            log.push("release:slot");
            held.release();
          },
        };
      },
    },
    authorityTransitions: {
      current: () =>
        facts.authority ? "authority-change" : transitions.current(),
      tryReserve: (kind) => {
        if (facts.authority) return null;
        const held = transitions.tryReserve(kind);
        if (!held) return null;
        log.push("hold:authority");
        return {
          kind,
          release: () => {
            log.push("release:authority");
            held.release();
          },
        };
      },
    },
    codexAgentOperationActive: () => facts.agent,
    connectorStartInFlight: () => (facts.starting ? Promise.resolve() : null),
    connector: () => ({
      isRunning: () => facts.running,
      hasUnresolvedEffect: () => facts.unresolved,
    }),
    coreAvailable: () => true,
    measuredRootIdentity: async () => {
      const call = count("measure");
      log.push("measure");
      during("measure", call);
      return facts.measured;
    },
    rules: ask,
    command: (command) =>
      verify(
        command as Extract<
          ProductConfigurationCommand,
          { kind: "computer.verify-workspace" }
        >,
      ),
    stopConnector: async () => {
      const call = count("stop");
      log.push("stop");
      // Under way, as the owner's Stop finds it.
      await Promise.resolve();
      during("stop", call);
      if (answer(script.stop, call, "ok" as const) !== "ok")
        throw new Error("CONNECTOR_STOP_UNCONFIRMED");
      facts.running = false;
    },
    startConnector: async () => {
      const call = count("start");
      log.push("start repair=false resume=true");
      const reply = answer(script.start, call, "started" as const);
      if (script.during?.some((h) => h.on === "start" && h.call === call)) {
        const aborted = new Promise<void>((resolve) => (starting = resolve));
        await Promise.resolve();
        during("start", call);
        await aborted;
        starting = null;
        return { ok: false };
      }
      if (reply === "unknown") throw new Error("LOST_START_REPLY");
      if (reply === "refused") return { ok: false };
      facts.running = true;
      settings.revision++;
      settings.setup.connect.unavailable = null;
      settings.connectors.secureMcp.runtime = {
        ...ready().connectors.secureMcp.runtime!,
      };
      return { ok: true };
    },
    cancelConnectorStart: () => {
      // Without a start under way the present cancellation is nothing.
      if (!starting) return;
      log.push("cancel-start");
      starting();
    },
    changed: () => log.push("changed"),
    later: (work) => {
      const timer = { work, live: true };
      timers.push(timer);
      log.push("wait");
      return () => {
        if (!timer.live) return;
        timer.live = false;
        log.push("cancel-wait");
      };
    },
  };
  recheck = createMarkRecheck(ports);

  // Runs started by a command or a timer finish on their own.
  const flush = async () => {
    do
      for (let turn = 0; turn < 40; turn++)
        await new Promise((resolve) => setImmediate(resolve));
    while (asking > 0);
    await stops;
  };

  async function launch(
    step: Extract<Step, { do: "launch" }>,
  ): Promise<string> {
    let outcome = "";
    await startConnectorResume({
      resume: async (input, run) => {
        try {
          const status = await recheck.resume(input, run);
          outcome = status;
          return status;
        } catch (error) {
          // The desktop stages a rejected resume; the Go owner answers it.
          outcome = "unknown";
          throw error;
        }
      },
      rules: ports.rules,
      launch: {
        environment: step.environment ?? "preview",
        buildEnvironment: "preview",
        buildId: BUILD,
        previousRunClean: step.clean ?? true,
      },
      driftSettled: step.settled ?? true,
      snapshot,
      cancelled: () => cancelled,
      desktopAdmission: {
        closed: () => facts.closed,
        quitInProgress: facts.closed,
      },
      verifyWorkspace: (workspaceId) =>
        verify({ kind: "computer.verify-workspace", workspaceId }),
      start: () => ports.startConnector(),
      startupStage: () => {},
      window: () => null,
      startConnectorTransportWatch: () => {},
      finishConnectionCheck: () => {},
    });
    return outcome;
  }

  const observed: Observed[] = [];
  for (const step of steps) {
    log = [];
    let outcome: string | undefined;
    let view: string | null | undefined;
    if (step.do === "launch") outcome = await launch(step);
    else if (step.do === "command") {
      const reply = await recheck.around({ kind: "computer.any" }, async () => {
        if (step.write === "mark") mark(settings);
        if (step.write === "edit") {
          variants.edited(settings);
        }
        if (step.write === "acknowledge") {
          settings.revision++;
          settings.computer.pendingEdit = null;
        }
        if (step.write === "end-mark") {
          settings.revision++;
          settings.setup.computer.outcomeUnknown = false;
        }
        if (step.write === "check")
          await verify({
            kind: "computer.verify-workspace",
            workspaceId: WRITTEN,
          });
        return { ok: true, snapshot: snapshot() };
      });
      view =
        reply.snapshot.status === "ready"
          ? (reply.snapshot.folderCheck ?? null)
          : null;
    } else if (step.do === "stop") {
      cancelled = true;
      const reply = await ownerStop(false);
      view =
        reply.snapshot.status === "ready"
          ? (reply.snapshot.folderCheck ?? null)
          : null;
    } else if (step.do === "supersede") cancelled = true;
    else if (step.do === "set") Object.assign(facts, step.facts);
    else if (step.do === "restart") recheck = createMarkRecheck(ports);
    else {
      const timer = timers.filter((candidate) => candidate.live).pop();
      if (timer) {
        timer.live = false;
        log.push("fire");
        timer.work();
      }
    }
    await flush();
    observed.push({
      log,
      ...(outcome === undefined ? {} : { outcome }),
      ...(view === undefined ? {} : { view }),
      settings: settingsSeen(settings),
    });
  }
  return { initial, observed };
}

const cases: Record<string, unknown>[] = [];
const sessions: { name: string; script: Script; steps: readonly Step[] }[] = [];
function session(name: string, script: Script, steps: readonly Step[]) {
  sessions.push({ name, script, steps });
}

const launch = { do: "launch" } as const;
const command = { do: "command" } as const;
const fire = { do: "fire" } as const;
const stop = { do: "stop" } as const;

// ---- the launch without a mark
session("launch: the saved connection", { document: "ready" }, [
  launch,
  command,
]);
session("launch: folders of an older build first", { document: "older" }, [
  launch,
]);
session(
  "launch: a failed folder check",
  { document: "older", verify: ["passed", "failed"] },
  [launch, command],
);
session(
  "launch: a lost folder check",
  { document: "older", verify: ["lost"] },
  [launch, command],
);
session(
  "launch: a second write beside the check",
  { document: "older", verify: ["second-write"] },
  [launch],
);
session("launch: the folder check did not settle", { document: "ready" }, [
  { do: "launch", settled: false },
]);
session("launch: the owner took the connector over", { document: "ready" }, [
  { do: "supersede" },
  launch,
]);
session("launch: after Quit", { document: "ready", facts: { closed: true } }, [
  launch,
]);
session("launch: after an unclean end", { document: "ready" }, [
  { do: "launch", clean: false },
]);
session("launch: another environment", { document: "ready" }, [
  { do: "launch", environment: "dev" },
]);
session("launch: the owner had stopped", { document: "stopped" }, [
  launch,
  command,
]);
session(
  "launch: a refused start is not repeated",
  { document: "ready", start: ["refused", "started"] },
  [launch, command, fire],
);
session(
  "launch: an unknown start is not repeated",
  { document: "ready", start: ["unknown", "started"] },
  [launch, command, fire],
);
session(
  "launch: the owner stops during a folder check",
  { document: "older", during: [{ on: "verify", call: 1, act: "owner-stop" }] },
  [launch, command],
);
session(
  "launch: a Stop that wrote nothing during a folder check",
  { document: "older", during: [{ on: "verify", call: 2, act: "noop-stop" }] },
  [launch],
);
session(
  "launch: Quit during a folder check",
  {
    document: "older",
    during: [{ on: "verify", call: 1, act: { closed: true } }],
  },
  [launch],
);
session(
  "launch: the owner stops during the start",
  { document: "ready", during: [{ on: "start", call: 1, act: "owner-stop" }] },
  [launch, command],
);

// ---- the file mark
session("mark: owed, checked and started at launch", { document: "marked" }, [
  launch,
  command,
]);
session(
  "mark: an unclean run pays at the next launch",
  { document: "marked" },
  [{ do: "launch", clean: false }, { do: "restart" }, launch],
);
session(
  "mark: the owner had stopped the connection",
  { document: "markedStopped" },
  [launch],
);
session(
  "mark: folders of an older build after the marked one",
  { document: "markedOlderOther" },
  [launch],
);
session(
  "mark: a refused start is not repeated",
  { document: "marked", start: ["refused", "started"] },
  [launch, command, { do: "restart" }, launch],
);
session("mark: the folder check settled or not", { document: "marked" }, [
  { do: "launch", settled: false },
]);
session("mark: after Quit", { document: "marked", facts: { closed: true } }, [
  launch,
  command,
  fire,
]);
session(
  "mark: two failed checks withdraw",
  { document: "marked", verify: ["failed"] },
  [launch, command, fire, command, fire],
);
session(
  "mark: a lost check reply",
  { document: "marked", verify: ["lost", "passed"] },
  [launch, fire],
);
session(
  "mark: another write beats the check three times",
  { document: "marked", verify: ["moved"] },
  [launch, fire, fire, fire, fire, fire],
);
session(
  "mark: a withdrawal not saved is owed",
  {
    document: "marked",
    verify: ["failed"],
    withdraw: ["unsaved", "ok"],
  },
  [launch, fire, command, fire],
);
session(
  "mark: busy when the last check fails",
  {
    document: "marked",
    verify: ["failed"],
    during: [{ on: "verify", call: 2, act: { editing: true } }],
  },
  [launch, fire, { do: "set", facts: { editing: false } }, fire],
);
session("mark: no folder was checked before", { document: "markedUnchecked" }, [
  launch,
]);
session(
  "mark: another directory at the path",
  { document: "marked", facts: { measured: { device: "5", inode: "99" } } },
  [launch, command],
);
session(
  "mark: the folder cannot be measured",
  { document: "marked", facts: { measured: null } },
  [launch],
);
session(
  "mark: the device number alone moved",
  { document: "marked", facts: { measured: { device: "6", inode: "98" } } },
  [launch],
);
session("mark: no folder is bound", { document: "markedUnbound" }, [launch]);
for (const [name, running, hold, release] of [
  ["a file change is reserved", false, { editing: true }, { editing: false }],
  ["a connector task is running", false, { slot: true }, { slot: false }],
  ["the authority is held", false, { authority: true }, { authority: false }],
  ["an Agent is working", false, { agent: true }, { agent: false }],
  ["the connector is starting", false, { starting: true }, { starting: false }],
  ["a task may use the connector", true, { task: true }, { task: false }],
] as const)
  session(
    `mark: waits while ${name}`,
    { document: "marked", facts: { running, ...hold } },
    [launch, command, fire, { do: "set", facts: release }, fire],
  );
session("mark: waits for a delivered edit", { document: "edited" }, [
  launch,
  command,
  { do: "command", write: "acknowledge" },
]);
session(
  "mark: an unconfirmed connector effect",
  { document: "marked", facts: { unresolved: true } },
  [launch, command],
);
session(
  "mark: an uncertain connector record",
  { document: "markedUncertain" },
  [launch, command],
);
session("mark: nothing before the launch looked", { document: "marked" }, [
  command,
  fire,
]);
session("mark: no plain resume once it has gone", { document: "ready" }, [
  { do: "launch", settled: false },
  command,
]);

const edited = [
  { do: "launch", settled: false, clean: false },
  { do: "set", facts: { running: true } },
  { do: "command", write: "mark" },
] as const;
session("edit: stops, saves, checks and starts again", { document: "ready" }, [
  { do: "launch", settled: false },
  { do: "set", facts: { running: true } },
  { do: "command", write: "edit" },
  command,
  { do: "command", write: "acknowledge" },
  command,
]);
session("edit: no connector was owed", { document: "stopped" }, [
  { do: "launch", settled: false },
  { do: "command", write: "mark" },
  command,
]);
session(
  "edit: a running connection that could not return",
  { document: "stopped" },
  [...edited, command, { do: "set", facts: { running: false } }, command],
);
session(
  "edit: busy after the rules answered",
  {
    document: "ready",
    during: [{ on: "measure", call: 1, act: { agent: true } }],
  },
  [...edited, command],
);
session(
  "edit: an unconfirmed stop is not repeated",
  { document: "ready", stop: ["unconfirmed"] },
  [...edited, command, command, fire],
);
session(
  "edit: a drained record not saved",
  { document: "ready", record: ["unsaved"] },
  [...edited, fire, fire],
);
session(
  "edit: the folder is another directory while connected",
  { document: "ready" },
  [
    { do: "launch", settled: false },
    { do: "set", facts: { running: true, measured: null } },
    { do: "command", write: "mark" },
    command,
  ],
);
for (const [name, stopped] of [
  ["gives the connector back", false],
  ["leaves it to the owner who stopped it", true],
] as const)
  session(
    `edit: the owner's own check ${name}`,
    { document: "ready", verify: ["failed", "failed", "passed"] },
    [
      ...edited,
      fire,
      command,
      ...(stopped ? [stop] : []),
      { do: "command", write: "check" },
      command,
    ],
  );
session(
  "edit: the owner's choice drops the delay",
  { document: "ready", verify: ["failed"] },
  [
    { do: "launch", settled: false },
    { do: "command", write: "mark" },
    { do: "command", write: "end-mark" },
    command,
  ],
);
session(
  "edit: the owner stops during the drain",
  { document: "ready", during: [{ on: "stop", call: 1, act: "owner-stop" }] },
  [...edited, command],
);
session(
  "edit: the owner stops during the start",
  { document: "ready", during: [{ on: "start", call: 1, act: "owner-stop" }] },
  [...edited, command],
);
session(
  "edit: the owner's Stop ends the debt",
  { document: "ready", verify: ["failed", "passed"] },
  [...edited, stop, fire, command],
);

// Two rows the Go owner answers more narrowly than this desktop did: here an
// effect that turned open behind the check is still recorded as drained, and a
// Stop that had nothing to write still lets the run under way start.
session(
  "drain: the effect turns open behind the measurement",
  {
    document: "marked",
    facts: { running: true },
    during: [
      { on: "measure", call: 1, act: { running: false, unresolved: true } },
    ],
  },
  [launch],
);
session(
  "edit: a Stop that wrote nothing, during the check",
  { document: "ready", during: [{ on: "verify", call: 1, act: "noop-stop" }] },
  [...edited],
);

// ---- the update that was called off

type Update = Readonly<{
  name: string;
  wasRunning?: boolean;
  quit?: boolean;
  before?: (s: ProductSettings) => void;
  // After the drain's own record.
  stopped?: (s: ProductSettings) => void;
  current?: (s: ProductSettings) => void;
}>;

async function update(row: Update) {
  const before = ready();
  row.before?.(before);
  const ruling = await goSettingsRules(
    before.revision,
    settingsFacts(before),
    settingsCommand({
      kind: "publishStop",
      now: AT,
      input: { purpose: "update" },
    }),
  );
  if (ruling.status !== "answered") throw new Error("PUBLISH_STOP_REFUSED");
  const stopped = ProductSettingsSchema.parse(
    withStopRecord(before, ruling.patch),
  );
  row.stopped?.(stopped);
  const current = structuredClone(stopped);
  row.current?.(current);
  const log: string[] = [];
  const recovery = createUpdateAbortConnectorRecovery({
    before: { status: "ready", settings: before },
    wasRunning: row.wasRunning ?? true,
    current: () => ({ status: "ready", settings: current }),
    releaseAdmission: async () => {},
    // As the update owner wires it.
    resumeConnector: async () => {
      if (row.quit) return;
      log.push("start repair=false resume=true");
    },
  });
  recovery.recordDrained({ status: "ready", settings: stopped });
  await recovery.release();
  await recovery.release();
  return {
    name: `update: ${row.name}`,
    op: "update",
    input: {
      wasRunning: row.wasRunning ?? true,
      quit: row.quit ?? false,
      before,
      stopped,
      current,
    },
    log,
  };
}

const updates: Update[] = [
  { name: "exactly the drained record" },
  { name: "not running", wasRunning: false },
  { name: "Quit", quit: true },
  { name: "a later write", current: (s) => void s.revision++ },
  {
    name: "an unknown mark before",
    before: (s) => void (s.setup.computer.outcomeUnknown = true),
  },
  { name: "nothing to drain", before: variants.stopped },
  {
    name: "another runtime recorded",
    stopped: (s) =>
      void (s.connectors.secureMcp.runtime!.runtimeGeneration = OLD_BUILD),
  },
];

// ---- the resume's own verification refresh

const attachment = {
  workspaceId: WRITTEN,
  runtimeGeneration: RUNTIME,
  computerGeneration: 7,
  buildId: BUILD,
  challengeSha256: "e".repeat(64),
  receiptSha256: "f".repeat(64),
  tunnelId: "tunnel_fixture",
  connectorGeneration: 3,
  verifiedAt: AT,
};
const challenge = {
  value: "one",
  challengeSha256: "e".repeat(64),
  runtimeGeneration: RUNTIME,
  computerGeneration: 7,
  buildId: BUILD,
  preparedAt: AT,
};

type Change = (s: any) => void;

// The write a check of the written folder makes, without and with the move of
// both generations.
const kept: Change = (s) => {
  s.revision++;
  folderOf(s, WRITTEN).accessCheck = access(s.computer.generation);
  s.setup.computer.verified = {
    ...witness(),
    configRevision: s.computer.generation,
  };
};
const moved: Change = (s) => {
  const connector = s.connectors.secureMcp;
  s.computer.generation++;
  kept(s);
  if (connector.runtime !== null) connector.generation++;
  connector.runtime = null;
  connector.challenge = null;
  connector.attachment = null;
  s.setup.connect = {
    ...s.setup.connect,
    configured: true,
    reachable: "unknown",
    verified: null,
    unavailable: null,
  };
};
const drainedBefore: Change = (s) => {
  s.connectors.secureMcp.runtime.state = "unreachable";
  s.setup.connect.unavailable = "CONNECTOR_UPDATE_DRAINED";
};
const drainedMoved: Change = (s) => {
  s.computer.generation++;
  kept(s);
  s.connectors.secureMcp.runtime.computerGeneration = s.computer.generation;
  s.connectors.secureMcp.challenge = null;
  s.connectors.secureMcp.attachment = null;
};

// The sections the rule reads: a row carries no more.
const read = (s: any) => ({
  revision: s.revision,
  nativeHosts: s.nativeHosts,
  computer: s.computer,
  setup: { computer: s.setup.computer, connect: s.setup.connect },
  connectors: s.connectors,
});

const owns: unknown[] = [];
function own(
  name: string,
  write: Change,
  change: Change = () => {},
  prior?: Change,
) {
  const before: any = ready();
  prior?.(before);
  const after = structuredClone(before);
  write(after);
  change(after);
  owns.push({
    name: `own: ${name}`,
    op: "own",
    input: {
      before: read(before),
      after: read(after),
      workspaceId: WRITTEN,
      buildId: BUILD,
    },
    own: isOwnVerificationRefresh(before, after, WRITTEN, BUILD),
  });
}

const connector = (s: any) => s.connectors.secureMcp;
const written = (s: any) => folderOf(s, WRITTEN);

for (const [label, write, prior] of [
  ["kept", kept, undefined],
  ["moved", moved, undefined],
  ["drained", drainedMoved, drainedBefore],
] as const) {
  own(`${label}: the check alone`, write, undefined, prior);
  for (const [name, change] of [
    ["two writes", (s) => s.revision++],
    ["no write", (s) => s.revision--],
    ["a generation too far", (s) => s.computer.generation++],
    ["a generation back", (s) => s.computer.generation--],
    ["a task route", (s) => (s.nativeHosts.taskRoute = {})],
    ["a pending edit", (s) => (s.computer.pendingEdit = {})],
    ["an unknown connector", (s) => (s.setup.connect.outcomeUnknown = true)],
    ["an unknown mark", (s) => (s.setup.computer.outcomeUnknown = true)],
    ["not reachable", (s) => (s.setup.computer.reachable = "unknown")],
    ["no verification", (s) => (s.setup.computer.verified = null)],
    [
      "another folder verified",
      (s) => (s.setup.computer.verified.workspaceId = OTHER),
    ],
    [
      "verified by another build",
      (s) => (s.setup.computer.verified!.buildId = OLD_BUILD),
    ],
    [
      "verified at another generation",
      (s) => s.setup.computer.verified!.configRevision--,
    ],
    ["no check", (s) => delete written(s).accessCheck],
    [
      "a check of another build",
      (s) => (written(s).accessCheck!.buildId = OLD_BUILD),
    ],
    [
      "a check of another generation",
      (s) => written(s).accessCheck!.computerGeneration--,
    ],
    [
      "a check of another identity",
      (s) =>
        (written(s).accessCheck!.rootIdentity = { device: "5", inode: "99" }),
    ],
    ["another label", (s) => (written(s).label = "renamed")],
    ["another access", (s) => (written(s).access = "read")],
    ["a folder removed", (s) => s.computer.workspaces.shift()],
    ["another command grant", (s) => (s.computer.commands = "none")],
    ["another tunnel", (s) => (connector(s).tunnelId = "tunnel_other")],
    ["another credential", (s) => (connector(s).credential = "missing")],
    [
      "another tunnel client",
      (s) => (connector(s).tunnelClient.version = "2.0.0"),
    ],
    [
      "an app chosen",
      (s) =>
        (connector(s).chatgptApp = {
          name: "App",
          tunnelId: "tunnel_fixture",
          connectorGeneration: 3,
        }),
    ],
    [
      "an app check pending",
      (s) => (connector(s).appVerificationPending = false),
    ],
    [
      "a proof appeared",
      (s) => (connector(s).lastVerifiedAttachment = attachment),
    ],
    ["a challenge", (s) => (connector(s).challenge = challenge)],
    ["a live proof", (s) => (connector(s).attachment = attachment)],
    [
      "another runtime",
      (s) =>
        (connector(s).runtime = {
          ...ready().connectors.secureMcp.runtime,
          observedAt: "2026-10-02T01:00:00.000Z",
        }),
    ],
    ["another connector generation", (s) => connector(s).generation++],
    ["not configured", (s) => (s.setup.connect.configured = false)],
    ["reachable again", (s) => (s.setup.connect.reachable = "reachable")],
    ["connect verified", (s) => (s.setup.connect.verified = witness())],
    ["connect unavailable", (s) => (s.setup.connect.unavailable = "OTHER")],
    ["another action", (s) => (s.setup.connect.needsAction = "other")],
  ] as readonly [string, Change][])
    own(`${label}: ${name}`, write, change, prior);
}
own("moved: a runtime that was never there", moved, undefined, (s) => {
  connector(s).runtime = null;
});
own(
  "moved: a runtime that was never there, generation moved",
  moved,
  (s) => connector(s).generation++,
  (s) => {
    connector(s).runtime = null;
  },
);
own("drained: the runtime withdrawn", moved, undefined, drainedBefore);
const legacy: Change = (s) => {
  connector(s).attachment = attachment;
};
for (const [label, write] of [
  ["kept", kept],
  ["moved", moved],
] as const) {
  own(
    `${label}: a live-only proof moved to the last verified`,
    write,
    (s) => {
      connector(s).attachment = null;
      connector(s).lastVerifiedAttachment = attachment;
    },
    legacy,
  );
  own(
    `${label}: a live-only proof dropped`,
    write,
    (s) => (connector(s).attachment = null),
    legacy,
  );
}
own("kept: the last verified proof stays", kept, undefined, (s) => {
  connector(s).lastVerifiedAttachment = attachment;
});
own(
  "kept: the last verified proof leaves",
  kept,
  (s) => (connector(s).lastVerifiedAttachment = null),
  (s) => {
    connector(s).lastVerifiedAttachment = attachment;
  },
);

describe("the automatic resume as the desktop runs it", () => {
  it("records every path for the Go owner", async () => {
    for (const { name, script, steps } of sessions) {
      const { initial, observed } = await play(script, steps);
      cases.push({
        name,
        op: "session",
        input: { script, steps, document: initial },
        observed,
      });
    }
    for (const row of updates) cases.push(await update(row));
    cases.push(...(owns as Record<string, unknown>[]));
    expectGoldenTable(
      "connector-resume-cases",
      "farol.connector-resume-cases/1",
      cases as { name: string }[],
    );
  }, 300_000);
});
