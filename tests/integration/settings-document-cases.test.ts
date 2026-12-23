// The Settings document as the desktop writes it today, recorded as golden rows
// that Go replays (`modules/computer/app/services/settings` must answer the same
// codes, call the serving authority in the same order and leave the same bytes).
// Each step is one call of the real service over the real store, with Go's rules
// as the product composes them. Folders, hosts and runtimes are invented values:
// no folder is measured, no process is started.
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll, describe, it, vi } from "vitest";

import {
  ProductConfigurationService,
  ProductSettingsStore,
  workspaceCheckEvidence,
  type SettingsDeliveryStore,
} from "../../apps/desktop/configuration/product";
import { settingsDocumentDigest } from "../../apps/desktop/configuration/stop";
import { ownerComputerConsentDigest } from "../../src/modules/computer/infra/repo/consent";
import type { ProductSettings } from "../../src/pkg/product-settings/contract";
import { expectGoldenTable } from "../support/golden";
import { goSettingsRules } from "../support/rules";

const HOME = "/Users/fixture";
const SCOPE = {
  profileId: "00000000-0000-4000-8000-00000000f00d",
  ownerId: "owner-desktop",
};
const START = Date.parse("2026-10-04T09:00:00.000Z");

const roots: string[] = [];
// One spy for the whole file: the readback fault arms on the replacement.
let running: { fault: Fault | undefined; armed: boolean } | undefined;
const rename = fs.rename.bind(fs);
beforeAll(() => {
  vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
    await rename(from, to);
    if (running?.fault === "readback") running.armed = true;
  });
});
afterAll(async () => {
  vi.restoreAllMocks();
  for (const root of roots.splice(0)) {
    await fs.chmod(root, 0o700).catch(() => undefined);
    await fs.rm(root, { recursive: true, force: true });
  }
});

const sha = (bytes: string | Buffer) =>
  createHash("sha256").update(bytes).digest("hex").slice(0, 16);
const hex = (letter: string) => letter.repeat(64);
const uuid = (n: number) =>
  `00000000-0000-4000-8000-${n.toString(16).padStart(12, "0")}`;

/** How a state folder looks before the first call of a case. */
type Setup = Readonly<{
  /** The file as the named case's first folder ended, or began. */
  from?: string;
  /** Blanks after the text. */
  pad?: number;
  text?: string;
  base64?: string;
  state?:
    | "mode"
    | "symlink"
    | "hardlink"
    | "directory"
    | "legacy"
    | "readonly"
    | "open-root";
}>;
type Fault = "save" | "readback" | "publish" | "withdraw";
type Step = {
  m: string;
  a?: unknown[];
  /** The command Go's rules were asked, as sent. */
  c?: string;
  now: string;
  tasks?: boolean;
  fault?: Fault;
  r: string;
  e: string[];
  /** Digest of config.json after the call; empty where there is none. */
  d: string;
  /** Digest of the snapshot the desktop shows. */
  v: string;
  plan?: unknown;
};
type Case = { name: string; setup: Setup; steps: Step[] };

async function fileDigest(root: string): Promise<string> {
  try {
    return sha(await fs.readFile(path.join(root, "config.json")));
  } catch {
    return "";
  }
}

// The files other cases start from, by the name they are recorded under.
const files = new Map<string, string>();

async function prepare(setup: Setup): Promise<string> {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-document-")),
  );
  roots.push(root);
  const target = path.join(root, "config.json");
  const bytes =
    setup.base64 !== undefined
      ? Buffer.from(setup.base64, "base64")
      : setup.text !== undefined
        ? Buffer.from(setup.text + " ".repeat(setup.pad ?? 0))
        : setup.from !== undefined
          ? Buffer.from(files.get(setup.from)!)
          : null;
  if (setup.state === "directory") await fs.mkdir(target, { mode: 0o700 });
  else if (setup.state === "symlink") {
    await fs.writeFile(path.join(root, "other"), bytes ?? "", { mode: 0o600 });
    await fs.symlink(path.join(root, "other"), target);
  } else if (bytes !== null) {
    await fs.writeFile(target, bytes, { mode: 0o600 });
    if (setup.state === "mode") await fs.chmod(target, 0o644);
    if (setup.state === "hardlink")
      await fs.link(target, path.join(root, "other"));
  }
  if (setup.state === "legacy")
    await fs.writeFile(path.join(root, "product-settings.json"), "{}", {
      mode: 0o600,
    });
  if (setup.state === "readonly") await fs.chmod(root, 0o500);
  if (setup.state === "open-root") await fs.chmod(root, 0o755);
  return root;
}

/** One desktop process over one state folder, restarted by `initialize`. */
class Desktop {
  service!: ProductConfigurationService;
  private delivery!: SettingsDeliveryStore;
  readonly steps: Step[] = [];
  private command: string | undefined;
  private events: string[] = [];
  fault: Fault | undefined;
  private tasks = false;
  private complete = false;
  private ids = 1;
  armed = false;
  private clock = START;

  private constructor(readonly root: string) {}

  static async open(setup: Setup): Promise<Desktop> {
    const desktop = new Desktop(await prepare(setup));
    running = desktop;
    return desktop;
  }

  now(): string {
    return new Date(this.clock).toISOString();
  }

  nextId(): string {
    return uuid(this.ids++);
  }

  get settings(): ProductSettings | null {
    const snapshot = this.service.snapshot();
    return snapshot.status === "ready" ? snapshot.settings : null;
  }

  private async start(): Promise<void> {
    const store = new ProductSettingsStore(
      { root: this.root },
      {
        beforeCommit: async () => {
          if (this.fault === "save") throw new Error("SYNTHETIC_SAVE_FAILURE");
        },
      },
    );
    const load = store.load.bind(store);
    store.load = async () => {
      if (this.armed) {
        this.armed = false;
        this.events.push("readback-failed");
        throw new Error("SYNTHETIC_READBACK_FAILURE");
      }
      return load();
    };
    this.service = new ProductConfigurationService(store, {
      now: () => this.now(),
      id: () => this.nextId(),
      homeDirectory: HOME,
      settingsRules: async (revision, facts, command) => {
        this.command = command;
        return goSettingsRules(revision, facts, command);
      },
      taskSettingsCompare: async () => {
        this.events.push("compare");
        return this.tasks;
      },
      taskModelPolicy: async () =>
        ({ status: "ready" }) as unknown as Awaited<
          ReturnType<
            NonNullable<
              ConstructorParameters<typeof ProductConfigurationService>[1]
            >["taskModelPolicy"] &
              object
          >
        >,
    });
    await this.service.initialize();
    this.service.attachComputerAuthority(async () => {
      if (this.fault === "withdraw") {
        this.events.push("withdraw-failed");
        throw new Error("SYNTHETIC_WITHDRAW_FAILURE");
      }
      this.events.push(`withdraw:${await fileDigest(this.root)}`);
      return {
        publish: async (published) => {
          if (this.fault === "publish") {
            this.events.push("publish-failed");
            throw new Error("SYNTHETIC_PUBLISH_FAILURE");
          }
          this.events.push(
            `publish:${await fileDigest(this.root)}:${sha(JSON.stringify(published))}`,
          );
        },
      };
    });
    this.delivery = this.service.attachSettingsDeliveryStore(SCOPE);
  }

  /** Makes one call and records what it did. */
  async call(
    m: string,
    a: unknown[] = [],
    options: Readonly<{
      fault?: Fault;
      tasks?: boolean;
      complete?: boolean;
    }> = {},
  ): Promise<Step> {
    this.clock += 1000;
    this.command = undefined;
    this.events = [];
    this.fault = options.fault;
    this.tasks = options.tasks ?? false;
    this.complete = options.complete ?? false;
    let plan: unknown;
    let r: string;
    if (m === "initialize") {
      await this.start();
      const snapshot = this.service.snapshot();
      r = snapshot.status === "ready" ? "ok" : snapshot.error;
      a = [uuid(this.ids > 1 ? this.ids - 1 : 0)];
    } else if (m === "deliveryRead") {
      r = (await this.delivery.read()).status;
    } else if (m === "deliveryReplace") {
      r = (await this.delivery.replace(a[0])).status;
    } else if (m === "deliveryFence") {
      r = await this.delivery.fence().then(
        () => "ok",
        () => "failed",
      );
    } else if (m === "originalStop") {
      const result = await this.service.commitOriginalStoppedSettings(
        a[0] as Parameters<
          ProductConfigurationService["commitOriginalStoppedSettings"]
        >[0],
        async (admitted) => {
          plan = admitted;
          this.events.push("intent");
        },
        () => true,
      );
      r = result.status;
      if (result.status === "committed")
        plan = { plan, receipt: result.receipt };
    } else {
      const method = (
        this.service as unknown as Record<
          string,
          (...args: unknown[]) => Promise<{ ok: boolean; error?: string }>
        >
      )[m]!;
      const args =
        m === "setSetupJourney" ? [a[0], () => this.complete] : [...a];
      const result = await method.apply(this.service, args);
      r = result.ok ? "ok" : result.error!;
    }
    this.fault = undefined;
    this.armed = false;
    const step: Step = {
      m,
      ...(a.length ? { a } : {}),
      ...(this.command ? { c: this.command } : {}),
      now: this.now(),
      ...(options.tasks ? { tasks: true } : {}),
      ...(options.fault ? { fault: options.fault } : {}),
      r,
      e: this.events,
      d: await fileDigest(this.root),
      v: sha(JSON.stringify(this.service.snapshot())),
      ...(plan ? { plan } : {}),
      ...(m === "setSetupJourney" && options.complete ? {} : {}),
    };
    if (m === "setSetupJourney") step.a = [a[0], options.complete ?? false];
    this.steps.push(step);
    return step;
  }

  text(): Promise<string> {
    return fs.readFile(path.join(this.root, "config.json"), "utf8");
  }
}

// ---- invented values ----

const identity = (n: number) => ({ device: "1", inode: String(n) });
const verification = (build = hex("c")) => ({
  profile: "readonly-computer/1",
  runtimeGeneration: hex("1"),
  buildId: build,
  protocol: "mcp/2025-06-18",
});
const client = {
  executablePath: "/opt/fixture/tunnel-client",
  executableSha256: hex("2"),
  version: "1.4.0",
  protocol: "openai-tunnel-client/v1",
};
const host = (over: Record<string, unknown> = {}) => ({
  executablePath: "/opt/fixture/codex",
  executableSha256: hex("a"),
  version: "0.153.4",
  protocol: "codex-app-server/v2",
  schemaSha256: hex("b"),
  buildId: hex("c"),
  ...over,
});
function taskSource(followup = true) {
  const binding = {
    executablePath: "/opt/fixture/codex",
    executableSha256: hex("a"),
    baseSchemaSha256: hex("b"),
  };
  return {
    handoff: {
      ...binding,
      status: "supported",
      contract: {
        version: "0.153.4",
        protocol: "codex-app-server/v2",
        schemaSha256: hex("d"),
        projectBoundCreateStatus: true,
      },
    },
    followup: followup
      ? {
          ...binding,
          status: "supported",
          contract: {
            kind: "codex-followup-schema/v1",
            protocol: "codex-app-server/v2",
            baseSchemaSha256: hex("d"),
            schemaSha256: hex("e"),
          },
        }
      : {
          ...binding,
          status: "unavailable",
          code: "CODEX_HOST_FOLLOWUP_UNAVAILABLE",
        },
  };
}

const live = (build = hex("c")) => ({
  model: "gpt-6-astra",
  executableSha256: hex("a"),
  schemaSha256: hex("b"),
  buildId: build,
});
const lineage = (workspaceId: string, computerGeneration: number) => ({
  ...live(),
  workspaceId,
  computerGeneration,
  transport: "codex-native-agent/spawn-prompt-sha256-v1",
  authorityRole: "agent",
  hostRole: null,
  delegationDigest: hex("5"),
  parentThreadSha256: hex("6"),
  childThreadSha256: hex("7"),
  boundedRunning: true,
  modelTurnsSubmitted: 1,
  fallbackAllowed: false,
  descendantCount: 0,
  resultRefProtocol: "codex-app-server",
  resultRetention: "durable",
  parentDelivery: "acknowledged",
  workspaceEnforcement: "not_verified",
});
const route = (settings: ProductSettings, now: string) => ({
  transport: "codex-shared-proxy/v1",
  socketPath: "/opt/fixture/codex.sock",
  expectedCodexHome: "/opt/fixture/home",
  workspaceId:
    settings.setup.computer.verified?.workspaceId ??
    settings.computer.workspaces[0]?.workspaceId ??
    uuid(1),
  projectId: uuid(900),
  projectRoot: `${HOME}/alpha`,
  projectIdentity: identity(11),
  gitCommonDirectory: `${HOME}/alpha/.git`,
  execution: { sandbox: "read-only", approvalPolicy: "on-request" },
  harness: "codex",
  computerGeneration: settings.computer.generation,
  hostGeneration: settings.nativeHosts.generation,
  approvedAt: now,
  expiresAt: Date.parse(now) + 60 * 60 * 1000,
});
const selection = (settings: ProductSettings, effect: number) => ({
  effectId: uuid(effect),
  expectedRevision: settings.revision,
  expectedDigest: settingsDocumentDigest(settings),
  computerGeneration: settings.computer.generation,
  connectorGeneration: settings.connectors.secureMcp.generation,
  consentDigest: ownerComputerConsentDigest(settings),
});
const runtime = (
  settings: ProductSettings,
  state: string,
  generation = hex("3"),
) => ({
  state,
  runtimeGeneration: generation,
  computerGeneration: settings.computer.generation,
  buildId: hex("c"),
});
const attachment = (settings: ProductSettings) => ({
  workspaceId: settings.computer.workspaces.length
    ? (settings.setup.computer.verified?.workspaceId ?? null)
    : null,
  runtimeGeneration:
    settings.connectors.secureMcp.runtime?.runtimeGeneration ?? hex("3"),
  computerGeneration: settings.computer.generation,
  buildId: hex("c"),
  challengeSha256:
    settings.connectors.secureMcp.challenge?.challengeSha256 ?? hex("4"),
  receiptSha256: hex("9"),
});
const pendingExpectation = (settings: ProductSettings) => {
  const connector = settings.connectors.secureMcp;
  return {
    tunnelId: connector.tunnelId ?? "tunnel_fixture",
    connectorGeneration: connector.generation,
    computerGeneration: settings.computer.generation,
    runtimeGeneration: connector.runtime?.runtimeGeneration ?? hex("3"),
    challengeSha256: connector.challenge?.challengeSha256 ?? hex("4"),
    buildId: hex("c"),
    workspaceId: settings.computer.workspaces.length
      ? (settings.setup.computer.verified?.workspaceId ?? null)
      : null,
  };
};
function drifted(settings: ProductSettings, index = 0) {
  const folder = settings.computer.workspaces[index]!;
  return [
    {
      workspaceId: folder.workspaceId,
      root: folder.root,
      rootIdentity: folder.rootIdentity ?? identity(11),
      observed: workspaceCheckEvidence(settings, folder.workspaceId),
    },
  ];
}
async function deliveryChange(
  desktop: Desktop,
  next: "prepare" | "clear" | "keep",
  invalidateVerification: boolean,
) {
  const settings = desktop.settings!;
  const saved = settings.computer.pendingEdit;
  const owned =
    saved && "backend" in saved
      ? {
          backend: saved.backend,
          operationId: saved.operationId,
          profileId: saved.profileId,
          workspaceId: saved.workspaceId,
          relativePath: saved.relativePath,
          computerGeneration: String(saved.computerGeneration),
          beforeSHA256: saved.beforeSha256,
          submittedAt: saved.submittedAt,
        }
      : undefined;
  const readiness = settings.setup.computer;
  const expected = {
    revision: String(settings.revision),
    current: {
      ...SCOPE,
      computerId: settings.computer.computerId,
      generation: String(settings.computer.generation),
    },
    ...(owned ? { pending: owned } : {}),
    verificationInvalidated:
      readiness.configured &&
      readiness.verified === null &&
      readiness.reachable === "unknown" &&
      readiness.outcomeUnknown &&
      readiness.unavailable === null &&
      readiness.needsAction === "Farol is checking folder access.",
  };
  const fresh = {
    backend: "go-owner-v2",
    operationId: desktop.nextId(),
    profileId: SCOPE.profileId,
    workspaceId: settings.computer.workspaces[0]?.workspaceId ?? uuid(1),
    relativePath: "notes/today.md",
    computerGeneration: String(settings.computer.generation),
    beforeSHA256: hex("8"),
    submittedAt: desktop.now(),
  };
  const replacement =
    next === "prepare" ? fresh : next === "keep" ? owned : undefined;
  return {
    expected,
    ...(replacement ? { next: replacement } : {}),
    invalidateVerification,
  };
}

/** A folder, a connector and a host that have each proved everything. */
async function enrich(desktop: Desktop): Promise<void> {
  const call = (m: string, ...a: unknown[]) => desktop.call(m, a);
  const view = () => desktop.settings!;
  await call("initialize");
  await call(
    "addWorkspace",
    { root: `${HOME}/alpha`, label: "Alpha", rootIdentity: identity(11) },
    "write",
  );
  await call(
    "addWorkspace",
    { root: `${HOME}/beta`, label: "Beta", rootIdentity: identity(12) },
    "read",
  );
  const [alpha] = view().computer.workspaces;
  const id = alpha!.workspaceId;
  await call("updateComputerCommands", "workspace");
  await call("updateComputerFilePolicy", "approved-roots-v1");
  await call("recordComputerVerification", id, verification(), {
    rootIdentity: identity(11),
    gitMetadata: {
      gitDirectory: `${HOME}/alpha/.git`,
      commonDirectory: `${HOME}/alpha/.git`,
    },
    checkId: uuid(700),
  });
  await call("updateWorkspaceGitHistory", id, true);
  await call("updateWorkspaceExclusions", id, [`${HOME}/alpha/private`]);
  await call("recordComputerVerification", id, verification(), {
    rootIdentity: identity(11),
  });
  await call("recordSecureMcpTunnelClient", client);
  await call("configureSecureMcpTunnel", { tunnelId: "tunnel_fixture" });
  await call("recordSecureMcpCredential", "stored");
  await call("recordSecureMcpRuntime", runtime(view(), "ready"));
  await call("selectSecureMcpChatGptApp", {
    name: "Canary",
    tunnelId: "tunnel_fixture",
    connectorGeneration: view().connectors.secureMcp.generation,
  });
  await call("recordSecureMcpChallenge", {
    challenge: uuid(800),
    runtimeGeneration: hex("3"),
    computerGeneration: view().computer.generation,
    buildId: hex("c"),
  });
  await call("recordSecureMcpAttachment", attachment(view()));
  await call("recordChatGptObservation", {
    ...verification(),
    state: "authenticated",
  });
  await call("recordCodexHost", host({ taskSource: taskSource() }));
  await call("recordCodexHostLiveVerification", live());
  await call(
    "recordCodexAgentVerification",
    lineage(id, view().computer.generation),
  );
  await call("recordCodexTaskRoute", route(view(), desktop.now()));
}

// ---- the paths that write ----

const WRITES: Record<string, (d: Desktop, fault: Fault) => Promise<unknown>> = {
  approval: (d, fault) => d.call("updateComputerCommands", ["none"], { fault }),
  quiet: (d, fault) =>
    d.call(
      "updateGeneral",
      [
        {
          openAtLaunch: "computer",
          sidebarDefault: "rail",
          activityDetail: "summary",
        },
      ],
      { fault },
    ),
  host: async (d, fault) => {
    const changed = [host({ buildId: hex("d"), taskSource: taskSource() })];
    await d.call("recordCodexHost", changed, { fault });
    if (d.settings) await d.call("recordCodexHost", changed);
  },
  credential: async (d, fault) => {
    await d.call("beginSecureMcpCredentialChange");
    const connector = d.settings!.connectors.secureMcp;
    await d.call(
      "completeSecureMcpCredentialChange",
      [{ tunnelId: connector.tunnelId }, connector.generation],
      { fault },
    );
  },
  delivery: async (d, fault) => {
    await d.call(
      "deliveryReplace",
      [await deliveryChange(d, "prepare", true)],
      { fault },
    );
    if (d.settings)
      await d.call("deliveryReplace", [
        await deliveryChange(d, "clear", false),
      ]);
  },
  stop: async (d, fault) => {
    await d.call("originalStop", [selection(d.settings!, 670)], { fault });
    if (d.settings) await d.call("originalStop", [selection(d.settings, 671)]);
  },
};

// ---- walk ----

function random(seed: number) {
  let state = seed >>> 0;
  const next = () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  return {
    int: (n: number) => Math.floor(next() * n),
    chance: (p: number) => next() < p,
    pick: <T>(values: readonly T[]): T =>
      values[Math.floor(next() * values.length)]!,
  };
}
type Random = ReturnType<typeof random>;

type Move = readonly [
  weight: number,
  make: (
    d: Desktop,
    s: ProductSettings,
    r: Random,
  ) => [string, unknown[]] | Promise<[string, unknown[]]>,
];

const folderId = (s: ProductSettings, r: Random) =>
  s.computer.workspaces.length && r.chance(0.95)
    ? r.pick(s.computer.workspaces).workspaceId
    : uuid(999);
const bound = (s: ProductSettings, id: string) =>
  s.computer.workspaces.find((folder) => folder.workspaceId === id);
const stale = (value: number, r: Random) =>
  r.chance(0.08) ? value + 1 : value;

const MOVES: readonly Move[] = [
  [
    5,
    (_d, s, r) => {
      const name = r.pick(["alpha", "beta", "gamma", "delta", ".ssh", "e/f"]);
      return [
        "addWorkspace",
        [
          {
            root: `${HOME}/${name}`,
            label: r.pick(["Alpha", "  Padded  ", "Work \u{1F4C1}", "a<b>&c"]),
            ...(r.chance(0.8) ? { rootIdentity: identity(11 + r.int(4)) } : {}),
          },
          s.computer.workspaces.length === 0
            ? "write"
            : r.pick(["read", "write"]),
        ],
      ];
    },
  ],
  [2, (_d, s, r) => ["removeWorkspace", [folderId(s, r)]]],
  [
    2,
    (_d, _s, r) => [
      "renameComputer",
      [r.pick(["This Mac", "Desk", "  Lap\u2028top  ", "Мак"])],
    ],
  ],
  [
    3,
    (_d, s, r) => {
      const id = folderId(s, r);
      const root = bound(s, id)?.root ?? `${HOME}/alpha`;
      return [
        "updateWorkspaceExclusions",
        [
          id,
          r.pick([
            [],
            [`${root}/private`],
            [`${root}/a`, `${root}/b`],
            [`/elsewhere`],
          ]),
        ],
      ];
    },
  ],
  [
    3,
    (_d, s, r) => [
      "updateWorkspaceAccess",
      [folderId(s, r), r.pick(["read", "write"])],
    ],
  ],
  [
    3,
    (_d, s, r) => [
      "updateWorkspaceGitHistory",
      [folderId(s, r), r.chance(0.5)],
    ],
  ],
  [
    4,
    (_d, _s, r) => [
      "updateComputerCommands",
      [r.pick(["none", "verification", "workspace", "workspace"])],
    ],
  ],
  [
    3,
    (_d, _s, r) => [
      "updateComputerFilePolicy",
      [r.pick(["", "approved-roots-v1", "approved-roots-v1"])],
    ],
  ],
  [
    6,
    (d, s, r) => {
      const id = folderId(s, r);
      return [
        "recordFolderAccessCheck",
        [
          id,
          stale(s.computer.generation, r),
          r.pick([hex("c"), hex("c"), hex("d")]),
          bound(s, id)?.rootIdentity ?? identity(11),
          r.chance(0.85),
          r.chance(0.5) ? d.nextId() : undefined,
          ...(r.chance(0.2) ? [true] : []),
        ],
      ];
    },
  ],
  [
    2,
    (_d, s, r) => {
      const id = folderId(s, r);
      return [
        "bindWorkspaceRootIdentity",
        [id, stale(s.revision, r), bound(s, id)?.root ?? HOME, identity(11)],
      ];
    },
  ],
  [
    8,
    (d, s, r) => {
      const id = folderId(s, r);
      const root = bound(s, id)?.root ?? HOME;
      return [
        "recordComputerVerification",
        [
          id,
          verification(r.pick([hex("c"), hex("c"), hex("d")])),
          {
            rootIdentity: identity(11),
            ...(r.chance(0.5) ? { checkId: d.nextId() } : {}),
            ...(r.chance(0.4)
              ? {
                  gitMetadata: r.pick([
                    null,
                    {
                      gitDirectory: `${root}/.git`,
                      commonDirectory: `${root}/.git`,
                    },
                    {
                      gitDirectory: `${HOME}/repo/.git/worktrees/w`,
                      commonDirectory: `${HOME}/repo/.git`,
                    },
                  ]),
                }
              : {}),
            ...(r.chance(0.3)
              ? { expectedRevision: stale(s.revision, r) }
              : {}),
          },
        ],
      ];
    },
  ],
  [3, (_d, s, r) => ["recordComputerMutationOutcomeUnknown", [folderId(s, r)]]],
  [
    3,
    (_d, s, r) =>
      s.computer.workspaces.length === 0
        ? ["captureLiveAttachment", []]
        : [
            "withdrawDriftedWorkspaceChecks",
            [drifted(s, r.int(s.computer.workspaces.length))],
          ],
  ],
  [2, () => ["recordSecureMcpTunnelClient", [client]]],
  [
    3,
    (_d, _s, r) => [
      "configureSecureMcpTunnel",
      [
        {
          tunnelId: r.pick([
            "tunnel_fixture",
            "tunnel_fixture",
            "tunnel_other",
          ]),
        },
      ],
    ],
  ],
  [
    3,
    (_d, _s, r) => [
      "recordSecureMcpCredential",
      [r.pick(["stored", "stored", "missing"])],
    ],
  ],
  [1, () => ["beginSecureMcpCredentialChange", []]],
  [
    3,
    (_d, s, r) => [
      "completeSecureMcpCredentialChange",
      [
        { tunnelId: s.connectors.secureMcp.tunnelId ?? "tunnel_fixture" },
        stale(s.connectors.secureMcp.generation, r),
        ...(r.chance(0.5) ? [stale(s.revision, r)] : []),
      ],
    ],
  ],
  [
    2,
    (_d, s, r) => [
      "releaseSecureMcpCredentialChange",
      [
        {
          generation: stale(s.connectors.secureMcp.generation, r),
          revision: stale(s.revision, r),
        },
      ],
    ],
  ],
  [
    3,
    (_d, s, r) => [
      "selectSecureMcpChatGptApp",
      [
        {
          name: r.pick(["Canary", "Canary Dev"]),
          tunnelId: s.connectors.secureMcp.tunnelId ?? "tunnel_fixture",
          connectorGeneration: stale(s.connectors.secureMcp.generation, r),
        },
      ],
    ],
  ],
  [
    9,
    (_d, s, r) => [
      "recordSecureMcpRuntime",
      [
        runtime(
          s,
          r.chance(0.05)
            ? "outcome_unknown"
            : r.pick(["ready", "ready", "ready", "unreachable"]),
          r.pick([hex("3"), hex("3"), hex("4")]),
        ),
      ],
    ],
  ],
  [
    7,
    (d, s, r) => [
      "recordSecureMcpChallenge",
      [
        {
          challenge: d.nextId(),
          runtimeGeneration:
            s.connectors.secureMcp.runtime?.runtimeGeneration ?? hex("3"),
          computerGeneration: stale(s.computer.generation, r),
          buildId: hex("c"),
        },
      ],
    ],
  ],
  [7, (_d, s) => ["recordSecureMcpAttachment", [attachment(s)]]],
  [
    3,
    (_d, s) => [
      "recordSecureMcpAppPending",
      [s.connectors.secureMcp.runtime?.runtimeGeneration ?? hex("3")],
    ],
  ],
  [
    3,
    (_d, s) => [
      "clearSecureMcpAppPendingBeforeSubmit",
      [pendingExpectation(s)],
    ],
  ],
  [
    3,
    (_d, s, r) => [
      "recordSecureMcpStopped",
      [
        r.pick([undefined, undefined, "TUNNEL_CLIENT_EXECUTABLE_UNSAFE"]),
        r.pick(["stop", "update"]),
        ...(r.chance(0.3) ? [stale(s.revision, r)] : []),
      ],
    ],
  ],
  [3, () => ["recordSecureMcpDrained", []]],
  [1, () => ["captureLiveAttachment", []]],
  [
    1,
    (_d, _s, r) => [
      "updateGeneral",
      [
        {
          openAtLaunch: r.pick(["home", "computer"]),
          sidebarDefault: r.pick(["full", "rail"]),
          activityDetail: r.pick(["summary", "technical"]),
        },
      ],
    ],
  ],
  [
    1,
    (_d, _s, r) => [
      "markSetupVisited",
      [r.pick(["chatgpt", "computer", "connect", "hosts", "verify"])],
    ],
  ],
  [
    2,
    (_d, _s, r) => [
      "setSetupJourney",
      [
        {
          currentStep: r.pick([
            "chatgpt",
            "computer",
            "connect",
            "hosts",
            "verify",
          ]),
          dismissed: r.chance(0.3),
        },
      ],
    ],
  ],
  [
    2,
    (_d, _s, r) => {
      const state = r.pick([
        "authenticated",
        "signed_out",
        "unreachable",
        "unsupported",
        "outcome_unknown",
      ]);
      return [
        "recordChatGptObservation",
        [
          state === "authenticated" ? { ...verification(), state } : { state },
          r.chance(0.5),
        ],
      ];
    },
  ],
  [
    5,
    (_d, _s, r) => [
      "recordCodexHost",
      [
        host({
          ...(r.chance(0.2) ? { buildId: hex("d") } : {}),
          ...(r.chance(0.6) ? { taskSource: taskSource(r.chance(0.7)) } : {}),
        }),
      ],
    ],
  ],
  [
    3,
    (_d, _s, r) => [
      "recordCodexHostLiveVerification",
      [live(r.pick([hex("c"), hex("c"), hex("d")]))],
    ],
  ],
  [
    4,
    (_d, s, r) => [
      "recordCodexAgentVerification",
      [
        lineage(
          s.setup.computer.verified?.workspaceId ?? folderId(s, r),
          stale(s.computer.generation, r),
        ),
      ],
    ],
  ],
  [
    1,
    (_d, _s, r) => [
      "recordCodexAgentFailure",
      [
        r.pick([
          "failed",
          "running",
          "outcome_unknown",
          "workspace_not_verified",
        ]),
      ],
    ],
  ],
  [
    1,
    (_d, _s, r) => [
      "recordCodexHostLiveFailure",
      [r.pick(["failed", "model_unavailable", "outcome_unknown"])],
    ],
  ],
  [
    1,
    (_d, _s, r) => [
      "recordCodexHostFailure",
      [r.pick(["unreachable", "unsupported"])],
    ],
  ],
  [1, () => ["clearCodexHost", []]],
  [
    4,
    (d, s, r) => [
      "recordCodexTaskRoute",
      [route(s, d.now()), ...(r.chance(0.2) ? [stale(s.revision, r)] : [])],
    ],
  ],
  [1, () => ["clearCodexTaskRoute", []]],
  [
    1,
    (_d, s) => [
      "clearPendingWorkspaceEdit",
      [s.computer.pendingEdit?.operationId ?? uuid(999)],
    ],
  ],
  [1, () => ["deliveryRead", []]],
  [
    5,
    async (d, s, r) => [
      "deliveryReplace",
      [
        await deliveryChange(
          d,
          s.computer.pendingEdit
            ? r.pick(["clear", "clear", "keep"])
            : r.pick(["prepare", "prepare", "clear"]),
          r.chance(0.35),
        ),
      ],
    ],
  ],
  [
    3,
    (_d, s, r) => {
      const chosen = selection(s, 600 + r.int(50));
      if (r.chance(0.1)) chosen.expectedDigest = hex("0");
      if (r.chance(0.05)) chosen.consentDigest = hex("0");
      return ["originalStop", [chosen]];
    },
  ],
];
const TOTAL = MOVES.reduce((sum, [weight]) => sum + weight, 0);

// Records that need each other: a single random move rarely reaches them.
async function connect(desktop: Desktop, r: Random): Promise<void> {
  const call = async (m: string, make: (s: ProductSettings) => unknown[]) => {
    if (desktop.settings) await desktop.call(m, make(desktop.settings));
  };
  await call("recordSecureMcpTunnelClient", () => [client]);
  await call("configureSecureMcpTunnel", () => [
    { tunnelId: "tunnel_fixture" },
  ]);
  await call("recordSecureMcpCredential", () => ["stored"]);
  await call("recordSecureMcpRuntime", (s) => [runtime(s, "ready")]);
  await call("recordSecureMcpChallenge", (s) => [
    {
      challenge: desktop.nextId(),
      runtimeGeneration: hex("3"),
      computerGeneration: s.computer.generation,
      buildId: hex("c"),
    },
  ]);
  if (r.chance(0.5)) {
    await call("recordSecureMcpAppPending", () => [hex("3")]);
    if (r.chance(0.5))
      await call("clearSecureMcpAppPendingBeforeSubmit", (s) => [
        pendingExpectation(s),
      ]);
  }
  await call("recordSecureMcpAttachment", (s) => [attachment(s)]);
  if (r.chance(0.5) && desktop.settings)
    await desktop.call("originalStop", [selection(desktop.settings, 660)]);
}

async function prove(desktop: Desktop): Promise<void> {
  const call = async (m: string, make: (s: ProductSettings) => unknown[]) => {
    if (desktop.settings?.computer.workspaces.length)
      await desktop.call(m, make(desktop.settings));
  };
  const id = () => desktop.settings!.computer.workspaces[0]!.workspaceId;
  await call("recordComputerVerification", () => [
    id(),
    verification(),
    {
      rootIdentity: identity(11),
      gitMetadata: {
        gitDirectory: `${HOME}/alpha/.git`,
        commonDirectory: `${HOME}/alpha/.git`,
      },
    },
  ]);
  await call("recordCodexHost", () => [host({ taskSource: taskSource() })]);
  await call("recordCodexHostLiveVerification", () => [live()]);
  await call("recordCodexAgentVerification", (s) => [
    lineage(id(), s.computer.generation),
  ]);
  await call("recordCodexTaskRoute", (s) => [route(s, desktop.now())]);
}

async function walk(desktop: Desktop, seed: number, steps: number) {
  const r = random(seed);
  while (desktop.steps.length < steps) {
    const settings = desktop.settings;
    if (!settings || r.chance(0.01)) {
      await desktop.call("initialize");
      continue;
    }
    if (r.chance(0.025)) {
      await connect(desktop, r);
      continue;
    }
    if (r.chance(0.02)) {
      await prove(desktop);
      continue;
    }
    let at = r.int(TOTAL);
    const move = MOVES.find(([weight]) => (at -= weight) < 0)!;
    const [m, a] = await move[1](desktop, settings, r);
    await desktop.call(m, a, {
      ...(r.chance(0.03)
        ? {
            fault: r.pick(["save", "readback", "publish", "withdraw"] as const),
          }
        : {}),
      tasks: r.chance(0.15),
      complete: r.chance(0.5),
    });
  }
}

// ---- the cases ----

type Document = Record<string, any>;

// Each makes one saved record disagree with what it depends on.
const STALE: Record<string, (d: Document) => void> = {
  unbound: (d) => delete d.computer.workspaces[0].rootIdentity,
  source: (d) =>
    (d.nativeHosts.codex.taskSource.localVerification.buildId = hex("0")),
  runtime: (d) => (d.connectors.secureMcp.runtime.connectorGeneration += 1),
  challenge: (d) =>
    (d.connectors.secureMcp.challenge = {
      value: uuid(801),
      challengeSha256: hex("4"),
      runtimeGeneration: hex("3"),
      computerGeneration: d.computer.generation,
      buildId: hex("0"),
      preparedAt: "2026-10-04T09:00:00.000Z",
    }),
  attachment: (d) =>
    (d.connectors.secureMcp.attachment.tunnelId = "tunnel_other"),
  agent: (d) => (d.nativeHosts.codex.agentVerification.buildId = hex("0")),
  generation: (d) => (d.computer.generation += 1),
  legacyPending: (d) => {
    const c = d.connectors.secureMcp;
    delete c.appVerificationPending;
    c.attachment = null;
    c.challenge = {
      value: uuid(802),
      challengeSha256: hex("4"),
      runtimeGeneration: c.runtime.runtimeGeneration,
      computerGeneration: c.runtime.computerGeneration,
      buildId: c.runtime.buildId,
      preparedAt: "2026-10-04T09:00:00.000Z",
    };
    d.setup.connect.outcomeUnknown = true;
    d.setup.connect.needsAction =
      "Check the pending ChatGPT connection result before sending another check.";
  },
  runtimeUnknown: (d) => {
    d.connectors.secureMcp.runtime.state = "outcome_unknown";
    d.setup.connect.outcomeUnknown = true;
  },
  appPending: (d) => {
    d.connectors.secureMcp.appVerificationPending = true;
    d.setup.connect.outcomeUnknown = true;
  },
  capturable: (d) => (d.connectors.secureMcp.lastVerifiedAttachment = null),
  drained: (d) => {
    d.connectors.secureMcp.runtime.state = "unreachable";
    d.connectors.secureMcp.challenge = null;
    d.connectors.secureMcp.attachment = null;
    d.setup.connect.unavailable = "CONNECTOR_UPDATE_DRAINED";
  },
};

async function probe(desktop: Desktop, which: number) {
  await desktop.call("initialize");
  const view = () => desktop.settings!;
  if (!desktop.settings?.computer.workspaces.length) return;
  await desktop.call("markSetupVisited", ["hosts"], { tasks: which % 3 === 0 });
  const id = view().computer.workspaces[0]!.workspaceId;
  // A probe whose first write was refused or lost has nothing further to show.
  switch (which % 5) {
    case 0:
      await desktop.call("recordComputerMutationOutcomeUnknown", [id]);
      await desktop.call("recordFolderAccessCheck", [
        id,
        view().computer.generation,
        hex("d"),
        identity(11),
        true,
        undefined,
      ]);
      break;
    case 1:
      await desktop.call("updateWorkspaceAccess", [id, "read"]);
      await desktop.call("recordSecureMcpStopped", [undefined, "update"]);
      break;
    case 2:
      await desktop.call("originalStop", [selection(view(), 650)]);
      await desktop.call("captureLiveAttachment");
      break;
    case 3:
      await desktop.call("deliveryReplace", [
        await deliveryChange(desktop, "prepare", true),
      ]);
      if (!desktop.settings) return;
      await desktop.call("deliveryReplace", [
        await deliveryChange(desktop, "clear", false),
      ]);
      break;
    case 4:
      await desktop.call("recordFolderAccessCheck", [
        id,
        view().computer.generation,
        hex("d"),
        identity(11),
        false,
        undefined,
      ]);
      await desktop.call("beginSecureMcpCredentialChange");
      break;
  }
}

// A document an older build could have saved, written as text so that its key
// order, spacing and number spellings are its own.
function older(base: Document, edit: (d: Document) => void): string {
  const copy = JSON.parse(JSON.stringify(base)) as Document;
  edit(copy);
  return JSON.stringify(copy);
}

// Truncated, overlong and surrogate sequences inside the first folder's label.
function illFormed(text: string): Buffer {
  const at = text.indexOf('"Alpha"');
  return Buffer.concat([
    Buffer.from(`${text.slice(0, at)}"Al`),
    Buffer.from([0xe2, 0x82, 0xff, 0xc0, 0xaf, 0xed, 0xa0, 0x80, 0xf4, 0x90]),
    Buffer.from(`pha"${text.slice(at + 7)}`),
  ]);
}

function readings(base: Document): [string, Setup][] {
  const text = JSON.stringify(base, null, 2);
  const minimal = older(base, (d) => {
    delete d.nativeHosts;
    delete d.connectors;
    delete d.setup.journey;
    delete d.computer.commands;
    delete d.computer.filePolicy;
    delete d.computer.pendingEdit;
    d.computer.workspaces = [];
    d.setup.computer.verified = null;
    d.setup.verify.verified = null;
  });
  const tasks = text.replace(
    '"computer": {',
    '"tasks": {"b": 1.0, "10": [1e21, 1e-7, -0, 1E400, 0.000001, 100e-2], "2": "\\ud800 \\u2028 \\u001f <>& \\/ \\ud83d\\ude00", "__proto__": {}, "b": 2},\n  "computer": {',
  );
  return [
    ["minimal", { text: minimal }],
    ["compact", { text: JSON.stringify(base) }],
    ["tasks", { text: tasks }],
    ["numbers", { text: text.replace('"schema": 1,', '"schema": 1.0e0,') }],
    [
      "repeated",
      { text: text.replace('"schema": 1,', '"schema": 9, "schema": 1,') },
    ],
    [
      "padded",
      {
        text: older(base, (d) => {
          d.computer.name = "\u00a0 Desk \ufeff";
          d.computer.workspaces[0].label = "\t Alpha \u3000";
        }),
      },
    ],
    [
      "history",
      {
        text: older(base, (d) => {
          delete d.connectors.secureMcp.lastVerifiedAttachment;
          delete d.connectors.secureMcp.challenge;
          delete d.nativeHosts.codex.taskSource;
          delete d.nativeHosts.codex.liveVerification;
          delete d.nativeHosts.codex.agentVerification;
          delete d.nativeHosts.taskRoute;
        }),
      },
    ],
    [
      "journal",
      {
        text: older(base, (d) => {
          d.computer.pendingEdit = {
            submittedAt: "2026-10-04T09:00:00Z",
            relativePath: "a/b",
            operationId: uuid(501),
            workspaceId: d.computer.workspaces[0].workspaceId,
            computerGeneration: 1,
          };
        }),
      },
    ],
    ["invalid-utf8", { base64: illFormed(text).toString("base64") }],
    ["bom", { text: `\ufeff${text}` }],
    ["syntax", { text: "{" }],
    ["trailing", { text: `${text}x` }],
    ["empty", { text: "" }],
    ["not-object", { text: "[]" }],
    ["unknown-root", { text: older(base, (d) => (d.extra = 1)) }],
    [
      "unknown-nested",
      { text: older(base, (d) => (d.connectors.secureMcp.extra = 1)) },
    ],
    [
      "unknown-proto",
      { text: text.replace('"schema": 1,', '"schema": 1, "__proto__": {},') },
    ],
    ["newer-schema", { text: older(base, (d) => (d.schema = 2)) }],
    ["revision-zero", { text: older(base, (d) => (d.revision = 0)) }],
    [
      "null-default",
      { text: older(base, (d) => (d.computer.commands = null)) },
    ],
    [
      "long-name",
      { text: older(base, (d) => (d.computer.name = "x".repeat(81))) },
    ],
    [
      "wide-name",
      { text: older(base, (d) => (d.computer.name = "\u{1F4C1}".repeat(80))) },
    ],
    [
      "bad-time",
      {
        text: older(
          base,
          (d) =>
            (d.setup.computer.verified.verifiedAt = "2026-02-30T00:00:00.000Z"),
        ),
      },
    ],
    [
      "bad-exclusion",
      {
        text: older(
          base,
          (d) =>
            (d.computer.workspaces[0].excludedPaths = [
              d.computer.workspaces[0].root,
            ]),
        ),
      },
    ],
    ["too-large", { text, pad: 256 * 1024 }],
    ["mode", { text, state: "mode" }],
    ["symlink", { text, state: "symlink" }],
    ["hardlink", { text, state: "hardlink" }],
    ["directory", { state: "directory" }],
    ["legacy-name", { text, state: "legacy" }],
    ["legacy-name-empty", { state: "legacy" }],
    ["open-root", { text, state: "open-root" }],
    ["readonly-first-run", { state: "readonly" }],
  ];
}

describe("the Settings document as golden rows", () => {
  it("records every call, its order and the bytes it left", async () => {
    const cases: Case[] = [];
    const add = (name: string, setup: Setup, desktop: Desktop) =>
      cases.push({ name, setup, steps: desktop.steps });

    const rich = await Desktop.open({});
    await enrich(rich);
    add("rich", {}, rich);
    files.set("rich", await rich.text());
    const base = JSON.parse(files.get("rich")!) as Document;

    for (const [name, setup] of readings(base)) {
      const desktop = await Desktop.open(setup);
      await desktop.call("initialize");
      await desktop.call("markSetupVisited", ["chatgpt"]);
      await desktop.call("renameComputer", ["Desk"]);
      add(`read/${name}`, setup, desktop);
    }

    // Withdrawals a load cannot save are held in memory.
    for (const [name, names] of [
      ["unbound", ["unbound"]],
      ["source", ["source"]],
      ["both", ["unbound", "source"]],
    ] as const) {
      const text = older(base, (d) => names.forEach((key) => STALE[key]!(d)));
      const setup: Setup = { text, state: "readonly" };
      const desktop = await Desktop.open(setup);
      await desktop.call("initialize");
      await fs.chmod(desktop.root, 0o700);
      await desktop.call("markSetupVisited", ["chatgpt"]);
      await desktop.call("recordCodexHost", [
        host({ taskSource: taskSource() }),
      ]);
      add(`held/${name}`, setup, desktop);
    }

    const stale = Object.keys(STALE);
    const pairs = [
      ...stale.map((one) => [one]),
      ...stale.flatMap((one, at) =>
        stale.slice(at + 1).map((two) => [one, two]),
      ),
    ];
    for (const [which, names] of pairs.entries()) {
      const text = older(base, (d) => names.forEach((key) => STALE[key]!(d)));
      // Every probe for a record alone, one of them for each pair.
      let first: string | undefined;
      for (const move of names.length === 1 ? [0, 1, 2, 3, 4] : [which]) {
        const desktop = await Desktop.open({ text });
        await probe(desktop, move);
        const name = `stale/${names.join("+")}/${move}`;
        add(name, first === undefined ? { text } : { from: first }, desktop);
        first ??= name;
      }
    }

    // Every failure of the writer on every path that writes, each followed by
    // the calls that show what stays fenced.
    for (const fault of ["save", "readback", "publish", "withdraw"] as const) {
      for (const [name, run] of Object.entries(WRITES)) {
        const setup: Setup = { from: "rich" };
        const desktop = await Desktop.open(setup);
        await desktop.call("initialize");
        await run(desktop, fault);
        if (desktop.settings)
          await desktop.call("markSetupVisited", ["connect"]);
        await desktop.call("deliveryRead");
        await desktop.call("deliveryFence");
        await desktop.call("markSetupVisited", ["verify"]);
        await desktop.call("initialize");
        add(`fault/${fault}/${name}`, setup, desktop);
      }
    }

    for (let seed = 1; seed <= 40; seed++) {
      const setup: Setup = seed % 4 === 0 ? {} : { from: "rich" };
      const desktop = await Desktop.open(setup);
      await desktop.call("initialize");
      await walk(desktop, seed * 7919, 60);
      add(`walk/${seed}`, setup, desktop);
    }

    expectGoldenTable(
      "settings-document-cases",
      "farol-settings-document-cases/1",
      cases,
    );
  }, 900_000);
});
