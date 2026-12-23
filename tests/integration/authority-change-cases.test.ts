// The change of the Computer's authority, its stop and its drain as the desktop
// runs them today, recorded as golden rows that Go replays
// (`tests/integration/authority`): every command must answer the same code,
// call the connector, the lifecycle, the stop journal, the settings and the
// receipt in the same order, hand the journal the same bytes and leave the same
// settings. The real pipeline, drain, connector stop, reservation, admission,
// settings service (with Go's rules) and settings store run over temporary
// folders. No process, tunnel, browser or account is involved.
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";

import {
  changesComputerAuthority,
  configurationAdmission,
  isDrainedWorkspaceChange,
} from "../../apps/desktop/configuration/admission";
import { createConfigurationDrain } from "../../apps/desktop/configuration/drain";
import { createConfigurationPipeline } from "../../apps/desktop/configuration/pipeline";
import { ProductSettingsStore } from "../../apps/desktop/configuration/product";
import { createConnectorStop } from "../../apps/desktop/connector/stop";
import { DesktopAdmission } from "../../apps/desktop/host/admission";
import { configurationFailures } from "../../apps/desktop/host/failure";
import { AuthorityTransitionReservation } from "../../apps/desktop/host/transition";
import { clearAndConfirmOriginalConnectorVerificationReceipt } from "../../src/modules/computer/infra/mcp/receipt";
import { ownerComputerConsentDigest } from "../../src/modules/computer/infra/repo/consent";
import { ownerSettingsComputerApproval } from "../../src/modules/computer/infra/repo/settings";
import {
  ProductConfigurationCommandSchema,
  ProductSettingsSchema,
  type ProductConfigurationResult,
} from "../../src/pkg/product-settings/contract";
import { connectorRuntimeUncertain } from "../../src/pkg/product-settings/uncertainty";
import {
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../fixtures/guided-onboarding";
import { expectGoldenTable } from "../support/golden";
import { RuledConfigurationService } from "../support/rules";

const NOW = "2026-10-04T09:00:00.000Z";
const id = (n: string) => `00000000-0000-4000-8000-0000000000${n}`;
const full = (bytes: string | Buffer) =>
  createHash("sha256").update(bytes).digest("hex");
const sha = (bytes: string | Buffer) => full(bytes).slice(0, 16);
const json = (value: unknown) => full(JSON.stringify(value));

// ---- starting documents ----

function document(change: (settings: any) => void = () => {}): string {
  const settings = guidedSettingsFixture() as any;
  change(settings);
  return `${JSON.stringify(ProductSettingsSchema.parse(settings), null, 2)}\n`;
}

/** Text that JSON has to escape, and text it must not. */
const AWKWARD = 'a "b" <c>&\u2028\u2029 \\ ж 😀 \t';

const documents: Record<string, string> = {
  ready: document(),
  // Nothing of the connector is live: the stop has no settings to write.
  idle: document((s) => {
    s.connectors.secureMcp.runtime = null;
    s.connectors.secureMcp.challenge = null;
    s.connectors.secureMcp.attachment = null;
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
  escaped: document((s) => {
    s.computer.name = 'Mac "<&>" ж 😀';
    s.computer.workspaces[0].root = '/tmp/a "b" <c>&\u2028 ж 😀';
    s.computer.workspaces[0].label = "Label \u2029 \\ <&>";
    const root = s.computer.workspaces[0].root as string;
    s.computer.workspaces[0].excludedPaths = ["z <&>", "ж", "\ue000", "😀"].map(
      (part) => `${root}/${part}`,
    );
  }),
  shell: document((s) => {
    s.computer.commands = "workspace";
    s.computer.filePolicy = "approved-roots-v1";
    s.computer.workspaces[0].access = "write";
    s.computer.workspaces[0].gitHistoryApproved = false;
    s.computer.workspaces[0].excludedPaths = [
      "/tmp/farol-onboarding-fixture/private",
    ];
  }),
  stale: document((s) => {
    s.computer.commands = "workspace";
    s.computer.filePolicy = "approved-roots-v1";
    s.computer.workspaces[0].accessCheck.computerGeneration = 2;
  }),
  unbound: document((s) => {
    delete s.computer.workspaces[0].rootIdentity;
    delete s.computer.workspaces[0].accessCheck;
  }),
  unknownComputer: document((s) => {
    s.computer.commands = "workspace";
    s.computer.filePolicy = "approved-roots-v1";
    s.setup.computer.outcomeUnknown = true;
  }),
  empty: document((s) => {
    s.computer.workspaces = [];
    s.setup.computer = { ...s.setup.computer, verified: null };
  }),
};

// ---- one desktop ----

type Facts = {
  agent?: boolean;
  closed?: boolean;
  running?: boolean;
  starting?: boolean;
  busy?: boolean;
  unresolved?: boolean;
  held?: boolean;
  unconfigured?: boolean;
};

type Plan = Facts &
  Readonly<{
    document?: string;
    custody?: "pending" | "throws";
    continuity?: "pending" | "throws";
    binding?: "none";
    /** What each call of hasUnconfirmedStop answers. */
    unconfirmed?: readonly (boolean | "throws")[];
    /** What happens at the first call of an event. */
    on?: readonly (readonly [string, string])[];
    /** Quit is pressed at this question whether the drain is current. */
    stale?: number;
    mismatch?: "runtime" | "backend" | "build";
    closure?: "none" | "open" | "runtime" | "backend";
    confirmed?: "none";
    removal?: "other";
    apply?: "refused" | "throws";
  }>;

type Row = {
  name: string;
  command: unknown;
  plan: Plan;
  r: string;
  e: string[];
  /** What the stop journal was handed: the admission and each phase. */
  journal: unknown[];
  /** The digest of config.json after the command. */
  d: string;
};

const binding = {
  buildId: "a".repeat(64),
  profileId: "profile",
  backendGeneration: "backend",
  runtimeId: "runtime",
  connectorGeneration: "1",
};

const removalDigest = (parentOperationId: string, effectId: string) =>
  json({
    schema: 1,
    parentOperationId,
    effectId,
    rootDevice: "1",
    rootInode: "2",
    priorReceiptDigest: null,
    readback: "verified-absent",
  });

const rename = fs.rename.bind(fs);
let renamed: (() => void) | undefined;
const roots: string[] = [];

beforeAll(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date(NOW));
  vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
    await rename(from, to);
    if (String(to).endsWith("config.json")) renamed?.();
  });
  vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterAll(async () => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

async function run(name: string, command: unknown, plan: Plan): Promise<Row> {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-authority-")),
  );
  roots.push(root);
  const state = path.join(root, "state");
  await fs.mkdir(state, { mode: 0o700 });
  const file = path.join(state, "config.json");
  await fs.writeFile(file, documents[plan.document ?? "ready"]!, {
    mode: 0o600,
  });
  const facts: Facts = {
    agent: plan.agent ?? false,
    closed: plan.closed ?? false,
    running: plan.running ?? false,
    starting: plan.starting ?? false,
    unresolved: plan.unresolved ?? false,
  };
  const events: string[] = [];
  const journal: unknown[] = [];
  let saveFails = false;
  let readback = false;
  let unreadable = false;
  renamed = () => {
    if (readback) {
      readback = false;
      unreadable = true;
    }
  };

  const store = new ProductSettingsStore(
    { root: state },
    {
      beforeCommit: async () => {
        if (saveFails) {
          saveFails = false;
          throw new Error("SYNTHETIC_SAVE_FAILURE");
        }
      },
    },
  );
  const load = store.load.bind(store);
  store.load = async () => {
    if (unreadable) {
      unreadable = false;
      throw new Error("SYNTHETIC_READBACK_FAILURE");
    }
    return load();
  };
  const service = new RuledConfigurationService(store, { now: () => NOW });
  await service.initialize();

  const admission = new DesktopAdmission({
    chatGptReadonlyTask: () => false,
    directChatStart: () => false,
    chatGptAttachmentTask: () => false,
    workspaceEdit: () => false,
    codexAgent: () => false,
    hostCheck: () => false,
    connectorStart: () => false,
  });
  if (plan.busy) admission.reserveAdmitted("connector-task");
  const transitions = new AuthorityTransitionReservation();
  if (plan.held) transitions.tryReserve("connector-start");

  const hooks = [...(plan.on ?? [])];
  const digest = async () => sha(await fs.readFile(file));
  const note = async (event: string) => {
    events.push(
      event === "phase:settings_intent" || event === "phase:settings_ack"
        ? `${event}@${await digest()}`
        : event,
    );
    for (let at = 0; at < hooks.length;) {
      const [on, action] = hooks[at]!;
      if (on !== event) {
        at += 1;
        continue;
      }
      hooks.splice(at, 1);
      if (action === "busy") admission.reserveAdmitted("connector-task");
      else if (action === "starting") facts.starting = true;
      else if (action === "gone") facts.running = false;
      else if (action === "agent") facts.agent = true;
      else if (action === "unresolved") facts.unresolved = true;
      else if (action === "save") saveFails = true;
      else if (action === "readback") readback = true;
      else if (action === "write") {
        const result = await service.updateGeneral({
          openAtLaunch: "home",
          sidebarDefault: "rail",
          activityDetail: "technical",
        });
        if (!result.ok) throw new Error("the other write was not made");
      } else if (action === "throw") throw new Error("SYNTHETIC_FAILURE");
      else throw new Error(`unknown action ${action}`);
    }
  };

  let asked = 0;
  const transitionsSeen = {
    withReservation: transitions.withReservation.bind(
      transitions,
    ) as AuthorityTransitionReservation["withReservation"],
    current: () => {
      asked += 1;
      events.push("current");
      return transitions.current();
    },
  } as unknown as AuthorityTransitionReservation;
  const admissions = {
    closed: () =>
      facts.closed === true ||
      (plan.stale !== undefined && asked >= plan.stale),
    withConfigurationRequest: <T>(work: () => Promise<T>) => work(),
    occupied: admission.occupied.bind(admission),
    acquire: admission.acquire.bind(admission),
    reserveAdmitted: admission.reserveAdmitted.bind(admission),
  } as unknown as DesktopAdmission;

  const unconfirmed = [...(plan.unconfirmed ?? [])];
  let confirmed = false;
  const lifecycle = {
    hasUnconfirmedStop: async () => {
      await note("unconfirmed");
      const next = unconfirmed.shift() ?? false;
      if (next === "throws") throw new Error("SYNTHETIC_FAILURE");
      return next;
    },
    beginStop: () => note("lifecycle:begin"),
    waitForStop: () => note("lifecycle:wait"),
    confirmStop: async () => {
      await note("lifecycle:confirm");
      confirmed = true;
    },
    confirmedOriginalStop: () =>
      confirmed && plan.confirmed !== "none"
        ? {
            lifecycleId: id("a1"),
            stopRevision: "1",
            preparationRevision: "0",
          }
        : null,
  };

  let closed = false;
  const core = {
    observeOriginalStop: async () => {
      await note("status");
      if (plan.custody === "throws") throw new Error("SYNTHETIC_FAILURE");
      return { restricted: plan.custody === "pending" };
    },
    observeComputerContinuity: async () => {
      await note("continuity");
      if (plan.continuity === "throws") throw new Error("SYNTHETIC_FAILURE");
      return {
        restricted: plan.continuity === "pending",
        pendingOperationId: undefined,
      };
    },
    currentComputerConnectorBinding: () =>
      plan.binding === "none" ? undefined : binding,
    beginOriginalStop: async (request: any) => {
      // The journal fills the host's own facts; the ids of this run are named.
      journal.push({
        ...request,
        operationId: id("01"),
        stopEffectId: id("02"),
        settingsEffectId: id("03"),
        cleanupEffectId: id("04"),
      });
      expect(
        new Set([
          request.operationId,
          request.stopEffectId,
          request.settingsEffectId,
          request.cleanupEffectId,
        ]).size,
      ).toBe(4);
      ids.set(request.operationId, id("01"));
      ids.set(request.stopEffectId, id("02"));
      ids.set(request.settingsEffectId, id("03"));
      ids.set(request.cleanupEffectId, id("04"));
      await note("admit");
      return {
        ...binding,
        ...(plan.mismatch === "runtime" ? { runtimeId: "other" } : {}),
        ...(plan.mismatch === "backend" ? { backendGeneration: "other" } : {}),
        ...(plan.mismatch === "build" ? { buildId: "b".repeat(64) } : {}),
      };
    },
    advanceOriginalStop: async (body: any) => {
      journal.push(JSON.parse(named(JSON.stringify(body))));
      await note(`phase:${body.phase}`);
    },
    closeComputerConnector: async () => {
      await note("connector:close");
      closed = true;
    },
    computerConnectorClosureReceipt: () =>
      closed && plan.closure !== "none"
        ? {
            operationId: id("c1"),
            result: {
              recovery: "recovery",
              binding: {
                ...binding,
                ...(plan.closure === "runtime" ? { runtimeId: "other" } : {}),
                ...(plan.closure === "backend"
                  ? { backendGeneration: "other" }
                  : {}),
              },
              closed: plan.closure !== "open",
            },
          }
        : undefined,
  };
  const ids = new Map<string, string>();
  const named = (text: string) => {
    let out = text;
    for (const [from, to] of ids) out = out.replaceAll(from, to);
    return out;
  };

  const connector = {
    isRunning: () => facts.running === true,
    hasUnresolvedEffect: () => facts.unresolved === true,
    observeStopAttempt: (work: () => Promise<void>) => work(),
    stop: () => note("connector:stop"),
  };
  const stopping = createConnectorStop({
    secureMcpConnectorRuntime: () => connector as never,
    desktopGoCore: () => core as never,
    saved: { get: () => null, set: () => {} },
    operationsStore: () => ({ record: () => {} }) as never,
    statePaths: () => ({ secureMcpLaunch: path.join(root, "launch") }),
    createLifecycle: () => lifecycle,
  });

  const { configurationFailure, transitionRefusal } = configurationFailures(
    () => service,
  );
  let active: string | null = null;
  const apply = async (): Promise<ProductConfigurationResult> => {
    await note("apply");
    if (plan.apply === "throws") throw new Error("SYNTHETIC_FAILURE");
    if (plan.apply === "refused")
      return configurationFailure("WORKSPACE_NOT_FOUND");
    return { ok: true, snapshot: service.snapshot() } as never;
  };
  const shared = {
    configuration: () => (plan.unconfigured ? null : service),
    desktopGoCore: () => core as never,
    desktopAdmission: admissions,
    connectorStartInFlight: () => (facts.starting ? Promise.resolve() : null),
    configurationFailure,
    transitionRefusal,
    authorityTransitions: transitionsSeen,
    activeAuthorityChangeKind: () => active as never,
    setActiveAuthorityChangeKind: (value: string | null) => {
      active = value;
    },
    codexAgentOperationActive: () => facts.agent === true,
    computerMcpLifecycle: () => lifecycle,
    configureAdmittedProduct: apply,
  };
  const drain = createConfigurationDrain({
    ...shared,
    secureMcpConnectorRuntime: () => connector as never,
    stopAndConfirmComputerMcp: stopping.stopAndConfirmComputerMcp,
    savedChatBridgeRuntime: () => null,
    statePaths: () => ({ secureMcpLaunch: path.join(root, "launch") }),
    ownerComputerConsentDigest,
    connectorRuntimeUncertain,
    clearAndConfirmOriginalConnectorVerificationReceipt: async (
      _root: string,
      parentOperationId: string,
      effectId: string,
    ) => {
      await note("receipt:remove");
      return {
        parentOperationId:
          plan.removal === "other" ? id("ff") : parentOperationId,
        effectId,
        readback: "verified-absent" as const,
        digest: removalDigest(named(parentOperationId), named(effectId)),
      };
    },
  });
  const pipeline = createConfigurationPipeline({
    ...shared,
    connectorRunning: () => facts.running === true,
    configureDrainedWorkspaceChange: drain.configureDrainedWorkspaceChange,
    deliverConfigurationReply: (_kind, result) => result,
  });

  let answer: string;
  try {
    const result = await pipeline.configureUnfencedProduct(command);
    answer = result.ok ? "ok" : result.error;
  } catch {
    answer = "throws";
  }
  // As the desktop holds it: parsed, its members in the schema's order.
  const parsed = ProductConfigurationCommandSchema.safeParse(command);
  return {
    name,
    command: parsed.success ? parsed.data : command,
    plan,
    r: answer,
    e: events,
    journal,
    d: await digest(),
  };
}

// ---- the rows ----

const workspaceId = fixtureWorkspaceId;
const rows: [string, unknown, Plan][] = [];
const row = (name: string, command: unknown, plan: Plan = {}) =>
  rows.push([name, command, plan]);

const renaming = { kind: "computer.rename", name: "Another" };
const access = {
  kind: "computer.update-access",
  workspaceId,
  access: "write",
};
const add = { kind: "computer.add-workspace", access: "read" };
const remove = { kind: "computer.remove-workspace", workspaceId };
const commands = { kind: "computer.update-commands", commands: "verification" };
const files = {
  kind: "computer.update-file-policy",
  filePolicy: "approved-roots-v1",
};
const general = {
  kind: "general.update",
  openAtLaunch: "home",
  sidebarDefault: "rail",
  activityDetail: "technical",
};
const key = {
  kind: "connector.configure",
  tunnelId: "tunnel_ui_fixture",
  runtimeKey: null,
};

// The pipeline: admission and the changes that never drain.
row("an unknown command", { kind: "computer.unheard-of" });
row("no settings service", renaming, { unconfigured: true });
row(
  "the browser is shown",
  { kind: "chatgpt.present-browser" },
  {
    agent: true,
    running: true,
  },
);
row("a free command beside everything", general, {
  agent: true,
  running: true,
  held: true,
});
row("a free command the change refuses", general, { apply: "refused" });
row("an Agent runs", renaming, { agent: true });
row("an Agent is named before the connector", renaming, {
  agent: true,
  running: true,
});
row("the connector runs", renaming, { running: true });
row("a task of the connector runs", renaming, { busy: true });
row(
  "a host change beside a running connector",
  { kind: "host.verify-codex" },
  {
    running: true,
    agent: true,
  },
);
row(
  "a host change beside no connector",
  { kind: "host.verify-codex" },
  {
    agent: true,
  },
);
// A start holds the connector's slot and the authority while it runs.
const start: Plan = { starting: true, busy: true, held: true };
row("a folder change while the connector starts", access, start);
row("a folder change while the connector starts and runs", access, {
  ...start,
  running: true,
});
row("a folder change beside a busy connector", access, {
  busy: true,
  running: true,
});
row("the key change", key);
row("the key change beside a running connector", key, {
  running: true,
  agent: true,
});
row("the key change while the authority is held", key, { held: true });
row("the key change beside a connector task", key, { busy: true });
row("the key change over an unfinished stop", key, { custody: "pending" });
row("the key change over an unreadable journal", key, { custody: "throws" });
row("the key change that is refused", key, { apply: "refused" });
row("the key change that throws", key, { apply: "throws" });
row("a change while the authority is held", renaming, { held: true });
row("a stopped change", renaming);
row("a stopped change over an unfinished stop", renaming, {
  custody: "pending",
});
row("a stopped change over an unreadable journal", renaming, {
  custody: "throws",
});
row("the lifecycle cannot begin a stop", renaming, {
  on: [["lifecycle:begin", "throw"]],
});
row("the lifecycle cannot confirm a stop", renaming, {
  on: [["lifecycle:confirm", "throw"]],
});
row("a stopped change that is refused", renaming, { apply: "refused" });
row("a stopped change that throws", renaming, { apply: "throws" });
row("a folder change with the connector stopped", access);
row("a folder change over an unconfirmed stop", access, {
  unconfirmed: [true],
});
row("a folder change over an unconfirmed stop while running", access, {
  unconfirmed: [true],
  running: true,
});
row("a folder change over an unreadable lifecycle", access, {
  unconfirmed: ["throws"],
});
row("a folder change over an unfinished stop", access, {
  custody: "pending",
});

// The drain.
const live: Plan = { running: true };
for (const [name, command] of [
  ["access", access],
  ["a new folder", add],
  ["a chosen folder", { ...add, selectionId: id("77") }],
  ["a removed folder", remove],
  ["commands", commands],
  ["the file policy", files],
] as const)
  row(`drain: ${name}`, command, live);
row("drain: awkward text", access, { ...live, document: "escaped" });
row(
  "drain: a folder that is not saved",
  { ...remove, workspaceId: id("66") },
  live,
);
row("drain: a busy connector", access, {
  ...live,
  on: [["unconfirmed", "busy"]],
});
row("drain: a starting connector", access, {
  ...live,
  on: [["unconfirmed", "starting"]],
});
row("drain: a continuity change is recorded", access, {
  ...live,
  continuity: "pending",
});
row("drain: the continuity cannot be read", access, {
  ...live,
  continuity: "throws",
});
row("drain: no binding", access, { ...live, binding: "none" });
row("drain: the connector is gone", access, {
  ...live,
  on: [["continuity", "gone"]],
});
row("drain: an unresolved effect", access, { ...live, unresolved: true });
row("drain: Quit", access, { ...live, closed: true });
row("drain: an uncertain runtime", access, {
  ...live,
  document: "uncertain",
});
row("drain: a stop appears unconfirmed", access, {
  ...live,
  unconfirmed: [false, true],
});
row("drain: the lifecycle turns unreadable", access, {
  ...live,
  unconfirmed: [false, "throws"],
});
row("drain: the journal refuses the stop", access, {
  ...live,
  on: [["admit", "throw"]],
});
for (const mismatch of ["runtime", "backend", "build"] as const)
  row(`drain: another ${mismatch} is admitted`, access, { ...live, mismatch });
for (const event of [
  "lifecycle:begin",
  "lifecycle:wait",
  "connector:stop",
  "connector:close",
  "lifecycle:confirm",
  "phase:stop_ack",
  "phase:settings_intent",
  "phase:settings_ack",
  "phase:cleanup_intent",
  "receipt:remove",
  "phase:cleanup_ack",
  "phase:prerequisite_complete",
])
  row(`drain: ${event} fails`, access, { ...live, on: [[event, "throw"]] });
row("drain: the stop is not confirmed", access, {
  ...live,
  confirmed: "none",
});
for (const closure of ["none", "open", "runtime", "backend"] as const)
  row(`drain: closure ${closure}`, access, { ...live, closure });
row("drain: the settings are not written", access, {
  ...live,
  on: [["phase:settings_intent", "save"]],
});
row("drain: the settings are not read back", access, {
  ...live,
  on: [["phase:settings_intent", "readback"]],
});
row("drain: nothing to stop in the settings", access, {
  ...live,
  document: "idle",
});
row("drain: another removal is certified", access, {
  ...live,
  removal: "other",
});
row("drain: the change is refused", access, { ...live, apply: "refused" });
row("drain: the change throws", access, { ...live, apply: "throws" });
// Not inside the settings writer's own turn, which another write waits for.
for (const event of [
  "lifecycle:begin",
  "phase:stop_ack",
  "phase:cleanup_intent",
])
  row(`drain: another write at ${event}`, access, {
    ...live,
    on: [[event, "write"]],
  });
row("drain: an Agent starts during the stop", access, {
  ...live,
  on: [["lifecycle:confirm", "agent"]],
});
row("drain: an effect turns unresolved", access, {
  ...live,
  on: [["phase:settings_ack", "unresolved"]],
});

describe("authority change golden rows", () => {
  it("records what the desktop does", async () => {
    const cases: Row[] = [];
    for (const [name, command, plan] of rows)
      cases.push(await run(name, command, plan));
    // Quit at every question whether the drain is still current.
    const whole = cases.find((c) => c.name === "drain: access")!;
    const questions = whole.e.filter((event) => event === "current").length;
    for (let stale = 1; stale <= questions; stale += 1)
      cases.push(
        await run(`drain: Quit at question ${stale}`, access, {
          ...live,
          stale,
        }),
      );
    expect(whole.r).toBe("ok");
    expectGoldenTable(
      "authority-change-cases",
      "farol.authority-change-cases.v1",
      [
        ...Object.entries(documents).map(([name, text]) => ({
          name: `document:${name}`,
          text,
        })),
        ...cases,
      ],
    );
  }, 300_000);

  it("records the rule of every command", () => {
    const kinds = ProductConfigurationCommandSchema.options.map(
      (option) => (option as any).shape.kind.value as string,
    );
    expectGoldenTable(
      "authority-change-kinds",
      "farol.authority-change-kinds.v1",
      kinds.map((name) => ({
        name,
        changes: changesComputerAuthority(name),
        drained: isDrainedWorkspaceChange(name),
        refusals: Array.from({ length: 8 }, (_, state) => {
          const answer = configurationAdmission(name, {
            agentActive: (state & 4) !== 0,
            connectorRunning: (state & 2) !== 0,
            workspaceDrainAvailable: (state & 1) !== 0,
          });
          return answer === "admitted" ? "" : answer;
        }),
      })),
    );
  });

  it("records the digests and the approval both sides must agree on", async () => {
    const texts = [
      { kind: "computer.rename", name: `  ${AWKWARD}end  ` },
      {
        kind: "computer.add-workspace",
        access: "write",
        selectionId: id("11"),
      },
      { kind: "computer.update-access", access: "read", workspaceId },
      {
        kind: "computer.update-exclusions",
        workspaceId,
        excludedPaths: ['a "<&>"', "ж/😀", "\u2028"],
      },
    ].map((input, at) => {
      const command = ProductConfigurationCommandSchema.parse(input);
      return {
        name: `command:${at}`,
        command,
        commandDigest: json(command),
        requestDigest: json({
          command,
          revision: 12,
          computerGeneration: 3,
          connectorGeneration: 2,
        }),
      };
    });
    const settings = Object.entries(documents).map(([name, text]) => {
      const parsed = ProductSettingsSchema.parse(JSON.parse(text));
      const { expiresAt: _, ...approval } = ownerSettingsComputerApproval(
        parsed,
        Date.parse(NOW),
      );
      return {
        name: `settings:${name}`,
        text,
        settingsDigest: json(parsed),
        consentDigest: ownerComputerConsentDigest(parsed),
        approval,
      };
    });
    const receipt = {
      recordedAt: NOW,
      truncated: false,
      entryCount: 2,
      operation: "workspace.list",
      workspaceId,
      callIdSha256: "c".repeat(64),
      challengeSha256: "d".repeat(64),
      schema: 1,
      generation: 4,
      turnId: "turn",
      participantId: "participant",
      taskEpoch: 0,
      taskId: "task",
      sessionId: AWKWARD,
      ownerId: "owner",
    };
    const receipts = [];
    const written = (value: object) =>
      Buffer.from(`${JSON.stringify(value, null, 2)}\n`);
    // Bytes that are not UTF-8, a sequence cut short among them, in a name.
    const [before, after] = written({ ...receipt, ownerId: "ow@@ner" })
      .toString()
      .split("@@");
    const malformed = Buffer.concat([
      Buffer.from(before!),
      Buffer.from([0xff, 0xc3, 0xe2, 0x82]),
      Buffer.from(after!),
    ]);
    // As many units as a name may hold, the last an escaped lone surrogate.
    const longest = written({ ...receipt, taskId: `${"a".repeat(119)}\ud800` });
    for (const [name, bytes] of [
      ["receipt:held", written(receipt)],
      ["receipt:none", null],
      ["receipt:malformed UTF-8", malformed],
      ["receipt:a lone surrogate", longest],
    ] as const) {
      const root = await fs.realpath(
        await fs.mkdtemp(path.join(os.tmpdir(), "farol-receipt-")),
      );
      roots.push(root);
      if (bytes)
        await fs.writeFile(
          path.join(root, "connector-verification-receipt.json"),
          bytes,
          { mode: 0o600 },
        );
      const proof = (await clearAndConfirmOriginalConnectorVerificationReceipt(
        root,
        id("01"),
        id("04"),
      )) as any;
      const evidence = {
        schema: 1,
        parentOperationId: id("01"),
        effectId: id("04"),
        rootDevice: proof.rootDevice,
        rootInode: proof.rootInode,
        priorReceiptDigest: proof.priorReceiptDigest,
        readback: "verified-absent",
      };
      expect(proof.digest).toBe(json(evidence));
      receipts.push({
        name,
        raw: bytes?.toString("base64") ?? "",
        priorReceiptDigest: proof.priorReceiptDigest,
        // Over a folder of device 1 and inode 2, so that the row stays put.
        removalDigest: json({ ...evidence, rootDevice: "1", rootInode: "2" }),
      });
    }
    expectGoldenTable(
      "authority-change-digests",
      "farol.authority-change-digests.v1",
      [...texts, ...settings, ...receipts],
    );
  });
});
