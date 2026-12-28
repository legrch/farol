// A pipe to the engine that a test of the update driver answers by hand, and what
// the engine and the ports say through it.
import { expect, vi } from "vitest";
import type { InstalledUpdaterPorts } from "../../src/modules/release/contract/updater";
import type { Client } from "../../apps/desktop/bridge/client.ts";
import type { Outcome } from "../../apps/desktop/bridge/wire.ts";
import { UpdateDriver } from "../../apps/desktop/update/driver/driver.ts";

export type Fields = Record<string, unknown>;

export const turn = () => new Promise<void>((done) => setImmediate(done));

export const settle = async () => {
  for (let index = 0; index < 3; index++) await turn();
};

export const context = { profileId: "profile", backendGeneration: "1" };

export const outcome = (value: unknown): Outcome =>
  ({
    requestId: "request",
    context,
    ...(value as Fields),
  }) as unknown as Outcome;

export const ok = (data: unknown = {}): Outcome =>
  outcome({ status: "ok", data });

export const required = [
  "recover",
  "discover",
  "download",
  "skip",
  "defer",
  "retain",
  "restart",
];

export type Request = {
  method: string;
  body: Fields;
  timeoutMs: number;
  operationId: string | undefined;
  reply(value: Outcome): void;
  fail(error: Error): void;
};

export const hex = (digit: string) => digit.repeat(64);

export const named = {
  handle: "stage-a",
  version: "2.0.0",
  buildId: hex("a"),
  archiveSha256: hex("b"),
  artifactSha256: hex("c"),
};

export const ready = {
  handle: named.handle,
  manifest: {
    version: named.version,
    buildId: named.buildId,
    archiveSha256: named.archiveSha256,
    artifactSha256: named.artifactSha256,
  },
};

export const atRest = (value: Fields = {}): Fields => ({
  initializing: false,
  view: { phase: "idle" },
  quit: { status: "idle" },
  handoffSafe: true,
  pending: 0,
  lost: false,
  ...value,
});

export const lostChannel = outcome({
  status: "unavailable",
  code: "update_unavailable",
});

export const commandPending = outcome({
  status: "unknown",
  code: "update_command_pending",
});

/** A pipe the test answers by hand; status gives `state`. */
export function pipe(chosen: Fields = {}) {
  const log: Request[] = [];
  const open: Request[] = [];
  const it_ = {
    state: atRest(),
    // Set to leave status unanswered.
    silent: false,
    log,
    client: {
      request: (name, body, options) =>
        new Promise<Outcome>((reply, fail) => {
          const request = {
            method: name.slice("release.update.".length),
            body: body as Fields,
            timeoutMs: options?.timeoutMs ?? 0,
            operationId: options?.operationId,
            reply,
            fail,
          };
          log.push(request);
          if (request.method === "status") {
            if (!it_.silent) reply(ok(it_.state));
          } else open.push(request);
        }),
    } satisfies Pick<Client, "request">,
    ports: {} as Record<string, ReturnType<typeof vi.fn>>,
    driver: undefined as unknown as UpdateDriver,
    sent: (method: string) => log.filter((item) => item.method === method),
    async take(method: string): Promise<Request> {
      await settle();
      const at = open.findIndex((item) => item.method === method);
      expect(at, `a waiting ${method}`).toBeGreaterThanOrEqual(0);
      return open.splice(at, 1)[0]!;
    },
    async effect(effect: Fields) {
      (await it_.take("next")).reply(ok({ effect }));
      await settle();
    },
    async answered(effect: string): Promise<Fields> {
      const request = await it_.take("answer");
      expect(request.body.effect).toBe(effect);
      request.reply(ok());
      await settle();
      return request.body.body as Fields;
    },
    // Publishes a view, as the state Go then shows.
    async publish(effect: string, view: Fields) {
      it_.state = { ...it_.state, view };
      await it_.effect({ effect, kind: "publish", view });
      await it_.answered(effect);
    },
    async lose() {
      (await it_.take("next")).reply(lostChannel);
      await settle();
    },
    async ready(state: Fields = {}) {
      it_.state = atRest(state);
      const initialized = it_.driver.initialize();
      (await it_.take("open")).reply(ok(it_.state));
      await initialized;
    },
  };
  // Every port waits unless a test says what it does.
  for (const name of [
    ...required,
    "prepareLocal",
    "applyOnQuit",
    "notice",
    "noticeSeen",
    "noticeFailureResolved",
    "readAutomaticUpdatePreference",
    "writeAutomaticUpdatePreference",
    "readInstallOnQuitPreference",
    "writeInstallOnQuitPreference",
  ])
    it_.ports[name] = vi.fn(() => new Promise(() => {}));
  it_.ports.now = vi.fn(() => 1_000);
  it_.ports.publish = vi.fn();
  it_.ports.cancelPending = vi.fn();
  Object.assign(it_.ports, chosen);
  it_.driver = new UpdateDriver(
    it_.client,
    it_.ports as unknown as InstalledUpdaterPorts,
  );
  return it_;
}

export const off = { status: "confirmed", enabled: false } as const;

export const quitOff = { ...off, scope: "install-on-normal-quit" } as const;

export const choices = {
  heldAutomaticUpdatePreference: off,
  heldInstallOnQuitPreference: quitOff,
};

export const noRelease = {
  ok: true,
  release: null,
  declinedBuildId: null,
  choices: { skippedVersion: null, deferredVersion: null },
} as const;

// What each port answers when it does what it was asked.
export const given: Record<string, unknown> = {
  recover: { ok: true, update: null },
  discover: noRelease,
  download: { ok: true, update: ready },
  retain: undefined,
  prepareLocal: { ok: true, update: ready },
  skip: { ok: true },
  defer: { ok: true },
  restart: { status: "accepted" },
  applyOnQuit: { status: "accepted" },
  notice: { key: "version:2.0.0", seen: false, blockedBy: null },
  noticeSeen: { ok: true },
  noticeFailureResolved: { ok: true },
  readAutomaticUpdatePreference: { status: "confirmed", enabled: false },
  readInstallOnQuitPreference: {
    status: "confirmed",
    scope: "install-on-normal-quit",
    enabled: false,
  },
  writeAutomaticUpdatePreference: { status: "confirmed", enabled: true },
  writeInstallOnQuitPreference: {
    status: "confirmed",
    scope: "install-on-normal-quit",
    enabled: true,
  },
};

export const choice = (status: string, code: string) => ({
  status,
  enabled: false,
  code,
});

export const failed = (code: string, recoveryRequired = true) => ({
  phase: "failed",
  code,
  recoveryRequired,
});

export const offered = {
  phase: "available",
  version: "2.0.0",
  deferred: false,
};

export const noticeLost = {
  notice: {
    key: "unconfirmed",
    seen: false,
    blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN",
  },
};

export const restart = {
  phase: "unavailable",
  code: "UPDATE_RESTART_REQUIRED",
};

export const unknownHandoff = failed("UPDATE_HANDOFF_UNKNOWN");

export const staging = failed("UPDATE_STAGING_OUTCOME_UNKNOWN");

export const lostAt: [string, string, Fields, Fields][] = [
  ["recover", "recover", {}, failed("UPDATE_RECOVERY_UNAVAILABLE")],
  // A search and the reading of a choice leave nothing unknown.
  ["discover", "discover", {}, restart],
  ["download", "download", {}, staging],
  ["retain", "retain", { package: named }, staging],
  ["prepareLocal", "prepareLocal", {}, failed("UPDATE_LOCAL_IMPORT_UNKNOWN")],
  [
    "skip",
    "skip",
    { buildId: hex("a") },
    failed("UPDATE_SKIP_OUTCOME_UNKNOWN"),
  ],
  [
    "defer",
    "defer",
    { buildId: hex("a") },
    failed("UPDATE_LATER_OUTCOME_UNKNOWN"),
  ],
  ["restart", "restart", { package: named }, unknownHandoff],
  [
    "applyOnQuit",
    "applyOnQuit",
    { package: named, deadlineAt: "5000" },
    unknownHandoff,
  ],
  ["notice", "notice", { view: offered }, { ...offered, ...noticeLost }],
  [
    "noticeSeen",
    "noticeSeen",
    { key: "version:2.0.0" },
    { ...offered, ...noticeLost },
  ],
  [
    "noticeFailureResolved",
    "noticeFailureResolved",
    {},
    { ...offered, ...noticeLost },
  ],
  [
    "readAutomaticUpdatePreference",
    "readAutomaticUpdatePreference",
    {},
    {
      ...restart,
      automaticUpdatePreference: choice(
        "blocked",
        "UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE",
      ),
    },
  ],
  [
    "readInstallOnQuitPreference",
    "readInstallOnQuitPreference",
    {},
    {
      ...restart,
      installOnQuitPreference: choice(
        "blocked",
        "UPDATE_QUIT_PREFERENCE_UNREADABLE",
      ),
    },
  ],
  [
    "writeAutomaticUpdatePreference",
    "writeAutomaticUpdatePreference",
    { enabled: true },
    {
      ...restart,
      automaticUpdatePreference: choice(
        "unknown",
        "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
      ),
    },
  ],
  [
    "writeInstallOnQuitPreference",
    "writeInstallOnQuitPreference",
    { enabled: true },
    {
      ...restart,
      installOnQuitPreference: choice(
        "unknown",
        "UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN",
      ),
    },
  ],
];

export const retained = { phase: "ready", version: "2.0.0", deferred: false };

// A driver that holds the package and shows it ready.
export async function holding(chosen: Fields = {}) {
  const wire = pipe(chosen);
  wire.ports.recover!.mockImplementationOnce(async () => ({
    ok: true,
    update: ready,
  }));
  await wire.ready(choices);
  await wire.effect({ effect: "1", kind: "recover" });
  await wire.answered("1");
  await wire.publish("2", retained);
  return wire;
}

export const quit = { kind: "ordinary-quit", deadlineAt: 3_000 } as const;

export const readyView = { phase: "ready", version: "2.0.0", deferred: false };

// The driver over the core that replaced the lost one, or null.
export function replaced(wire: ReturnType<typeof pipe>) {
  const next = pipe();
  const driver = wire.driver.successor(next.client);
  if (!driver) return null;
  next.driver = driver;
  return next;
}

export const notOpen = outcome({ status: "refused", code: "update_not_open" });

export const closedThere = outcome({
  status: "unavailable",
  code: "update_closed",
});

// A word that is only thrown, or compared with a thrown message, is not given:
// the port that throws it answers lost.
export const thrown = /(?:new Error\(|\.message\s*[!=]==)\s*$/u;
