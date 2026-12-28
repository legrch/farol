import { readdirSync, readFileSync } from "node:fs";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  InstalledUpdater,
  UpdateNoticeTimeoutError,
} from "../../../src/modules/release/app/installed";
import {
  InstalledUpdateViewSchema,
  updateBlockRepeats,
} from "../../../src/modules/release/contract/installed";
import type { InstalledUpdaterPorts } from "../../../src/modules/release/contract/updater";
import { decidedPorts } from "../../../tests/support/decided-ports";
import type { Client } from "./client.ts";
import { BridgeError, RequestNotSentError } from "./errors.ts";
import { UpdateDriver } from "./update.ts";
import type { Outcome } from "./wire.ts";

// Two replays share one scripted pipe. The scenario table says what each port is
// called with and what the desktop shows; the recorded exchange says what Go
// asked and answered when the same rows ran through the real adapter. Neither
// holds an expectation of this file.

type Fields = Record<string, unknown>;

type Step = Readonly<{
  do?: string;
  answer?: string;
  with?: unknown;
  progress?: unknown;
  reply?: Record<string, unknown[]>;
  at?: number;
  clock?: string;
  calls: unknown[][];
  view: unknown;
  done?: unknown[][];
  handoffSafe?: boolean;
  quit?: unknown;
}>;

// What a command step may carry, as the method of its name takes it.
type Command = Readonly<{
  do: string;
  manual: boolean;
  version: string;
  expectedBuildId?: string;
  request: unknown;
  key: string;
  enabled: boolean;
  scope?: "download-and-install";
}>;

type Table = Readonly<{
  codes: Record<
    "recheckable" | "confirmedOnly" | "final" | "unresolved",
    string[]
  >;
  values: Fields;
  givens: Record<string, { ports: string[]; steps: Step[] }>;
  cases: { name: string; given?: string; ports?: string[]; steps: Step[] }[];
}>;

// An event names its values by their place in the list.
type Event = [string, string | number, number?];

type Exchange = Readonly<{
  values: unknown[];
  rows: Record<string, Event[][]>;
}>;

type Codes = Readonly<{
  go: string[];
  ports: string[];
  desktop: string[];
  table: string[];
}>;

const fixture = <T>(name: string): T =>
  JSON.parse(
    readFileSync(
      new URL(`../../../tests/fixtures/${name}`, import.meta.url),
      "utf8",
    ),
  ) as T;
const table = fixture<Table>("release-updater-cases.json");
const recorded = fixture<Exchange>("release-update-wire.json");

// The rows the Go rules answer otherwise; the module document says how.
const differing = [
  "check: pinned: an UNKNOWN discovery code without the flag is not fenced",
  "download: pinned: an UNKNOWN download code without the flag is not fenced",
  "download: pinned: an UNKNOWN retention code without the flag is not fenced",
  "handoff: pinned: an unrecognized restart status stays applying",
];

function resolve(node: unknown): unknown {
  if (typeof node === "string" && node.startsWith("$")) {
    const name = node.slice(1);
    if (!(name in table.values)) throw new Error(`no value ${node}`);
    return resolve(table.values[name]);
  }
  if (Array.isArray(node)) return node.map(resolve);
  if (node !== null && typeof node === "object")
    return Object.fromEntries(
      Object.entries(node).map(([key, value]) => [key, resolve(value)]),
    );
  return node;
}

const json = <T>(value: T): T =>
  value === undefined ? value : (JSON.parse(JSON.stringify(value)) as T);
const canonical = (value: unknown): string =>
  JSON.stringify(value, (_key, entry: unknown) =>
    entry && typeof entry === "object" && !Array.isArray(entry)
      ? Object.fromEntries(Object.entries(entry).sort())
      : entry,
  );
const turn = () => new Promise<void>((done) => setImmediate(done));
const settle = async () => {
  for (let index = 0; index < 3; index++) await turn();
};

const context = { profileId: "profile", backendGeneration: "1" };
const outcome = (value: unknown): Outcome =>
  ({
    requestId: "request",
    context,
    ...(value as Fields),
  }) as unknown as Outcome;
const ok = (data: unknown = {}): Outcome => outcome({ status: "ok", data });

const ordered = [
  "download",
  "skip",
  "later",
  "restart",
  "confirm",
  "automatic",
  "onquit",
];

type Waiting = { body: Fields; reply: (value: Outcome) => void };

/** Plays Go: one recorded step at a time, as far as the driver lets it. */
class Recorded {
  queue: Event[] = [];
  state: unknown;
  readonly sent: (Waiting & { method: string })[] = [];
  readonly pending = new Map<string, ((value: Outcome) => void)[]>();
  private next: ((value: Outcome) => void) | null = null;
  private readonly answers = new Map<string, Waiting>();
  private readonly progress: Waiting[] = [];

  readonly client: Pick<Client, "request"> = {
    request: (name, body) =>
      new Promise<Outcome>((reply) => {
        const method = name.slice("release.update.".length);
        const { deadlineMillis: _deadline, ...rest } = body as Fields;
        if (method === "status")
          reply(
            this.state === undefined
              ? outcome({ status: "refused", code: "update_not_open" })
              : ok(this.state),
          );
        else if (method === "next") this.next = reply;
        else if (method === "answer")
          this.answers.set(rest.effect as string, { body: rest, reply });
        else if (method === "progress")
          this.progress.push({ body: rest, reply });
        else this.sent.push({ method, body: rest, reply });
        this.advance();
      }),
  };

  advance(): void {
    for (;;) {
      const event = this.queue[0];
      if (!event) return;
      const [kind, first, second] = event;
      const method = String(first);
      const value = (at: unknown) => recorded.values[at as number];
      if (kind === "state") {
        this.queue.shift();
        this.state = value(first);
      } else if (kind === "effect") {
        const reply = this.next;
        if (!reply) return;
        this.next = null;
        this.queue.shift();
        reply(ok({ effect: value(first) }));
      } else if (kind === "answer") {
        const expected = value(first) as { effect: string; kind: string };
        const got = this.answers.get(expected.effect);
        if (!got) return;
        expect(got.body, `answer of ${expected.kind}`).toStrictEqual(expected);
        this.answers.delete(expected.effect);
        this.queue.shift();
        got.reply(ok());
      } else if (kind === "progress") {
        const at = this.progress.findIndex(
          (item) => canonical(item.body) === canonical(value(first)),
        );
        if (at < 0) return;
        this.queue.shift();
        this.progress.splice(at, 1)[0]!.reply(ok());
      } else if (kind === "send") {
        const at = this.sent.findIndex((item) => item.method === method);
        if (at < 0) return;
        const item = this.sent.splice(at, 1)[0]!;
        // The legacy tape predates offer identity. Assert the additional
        // field separately from the original command bytes.
        const expected = ["download", "skip", "later"].includes(method)
          ? { ...(value(second) as Fields), offer: "legacy" }
          : value(second);
        expect(item.body, `body of ${first}`).toStrictEqual(expected);
        this.queue.shift();
        this.pending.set(method, [
          ...(this.pending.get(method) ?? []),
          item.reply,
        ]);
      } else if (kind === "done") {
        this.queue.shift();
        this.pending.get(method)?.shift()?.(outcome(value(second)));
      } else throw new Error(`unknown event ${kind}`);
    }
  }

  waits(method: string): boolean {
    return (this.pending.get(method)?.length ?? 0) > 0;
  }

  /** Every request the recording did not have. */
  unrecorded(): string[] {
    return [
      ...this.sent.map((item) => item.method),
      ...[...this.answers.keys()].map((id) => `answer ${id}`),
      ...this.progress.map(() => "progress"),
    ];
  }
}

const required = [
  "recover",
  "discover",
  "download",
  "skip",
  "defer",
  "retain",
  "restart",
];

type Held = {
  resolve(value: unknown): void;
  reject(error: Error): void;
};

function failure(answer: unknown): Error | null {
  const thrown = (answer as { throws?: unknown } | null)?.throws;
  if (thrown === "notice-timeout") return new UpdateNoticeTimeoutError();
  return thrown === "lost" ? new Error("answer lost") : null;
}

function harness(present: readonly string[], steps: Event[][] | undefined) {
  const peer = new Recorded();
  let now = 1_000;
  let unreadable = false;
  let calls: unknown[][] = [];
  let done: unknown[][] = [];
  let replies: Record<string, unknown[]> = {};
  const held = new Map<string, Held[]>();
  let progress: ((value: never) => void) | undefined;
  let updater: UpdateDriver;
  // Set once the driver may refuse a command without sending it.
  let closing = false;
  let started = false;
  let closes = 0;
  let simulated = false;
  let index = 0;

  const record = (port: string, args: unknown[]) => {
    const kept = [...args];
    while (kept.length > 0 && kept.at(-1) === undefined) kept.pop();
    calls.push([port, ...json(kept)]);
  };
  const scripted = (port: string) => {
    if (!replies[port]?.length) return null;
    const answer = replies[port].shift() as {
      during?: Command;
      then?: unknown;
    } | null;
    if (answer === null || typeof answer !== "object" || !("during" in answer))
      return { answer };
    issue(answer.during);
    return { answer: answer.then };
  };
  const settled = (port: string, answer: unknown) =>
    port === "retain" && answer === null ? undefined : answer;
  const asynchronous =
    (port: string) =>
    (...args: unknown[]) => {
      if (port === "download") {
        progress = args[1] as (value: never) => void;
        record(port, [args[0]]);
      } else record(port, args);
      const reply = scripted(port);
      if (!reply)
        return new Promise((resolve_, reject) => {
          held.set(port, [
            ...(held.get(port) ?? []),
            { resolve: resolve_, reject },
          ]);
        });
      const error = failure(reply.answer);
      return error
        ? Promise.reject(error)
        : Promise.resolve(settled(port, reply.answer));
    };

  const commands: Record<string, (step: Command) => Promise<unknown>> = {
    initialize: () => updater.initialize(),
    check: (step) => updater.check(step.manual),
    manualCheck: () => updater.manualCheck(),
    scheduledCheck: () => updater.scheduledCheck(),
    download: () => updater.download("legacy"),
    skip: () => updater.skip("legacy"),
    later: () => updater.later("legacy"),
    restart: () => updater.restart(),
    restartConfirmed: (step) => updater.restartConfirmed(step.version),
    prepareLocal: (step) => updater.prepareLocal(step.expectedBuildId),
    close: () => updater.close(),
    applyOnNormalQuit: (step) =>
      updater.applyOnNormalQuit(json(step.request) as never),
    acknowledgeNotice: (step) => updater.acknowledgeNotice(step.key),
    setAutomaticUpdatePreference: (step) =>
      updater.setAutomaticUpdatePreference(step.enabled, step.scope),
    setInstallOnQuitPreference: (step) =>
      updater.setInstallOnQuitPreference(step.enabled),
  };
  const issue = (request: Command) => {
    const name = request.do as string;
    const command = commands[name];
    if (!command) throw new Error(`no command ${name}`);
    if (name === "close" || name === "applyOnNormalQuit") closing = true;
    if (name === "close") closes++;
    const running = command(request);
    if (name === "initialize") started = true;
    void running.then(
      (result) => {
        done.push(result === undefined ? [name] : [name, json(result)]);
      },
      (error: Error) => {
        done.push([name, { rejects: error.message }]);
      },
    );
  };

  const ports: Record<string, unknown> = {
    now: () => {
      if (unreadable) throw new Error("clock unreadable");
      return now;
    },
    cancelPending: () => record("cancelPending", []),
    publish: (view: unknown) => {
      record("publish", [view]);
      const error = failure(scripted("publish")?.answer);
      if (error) throw error;
    },
  };
  for (const port of required) ports[port] = asynchronous(port);
  for (const port of present) ports[port] = asynchronous(port);
  if (present.includes("canInstallOnNormalQuit"))
    ports.canInstallOnNormalQuit = () => {
      record("canInstallOnNormalQuit", []);
      const reply = scripted("canInstallOnNormalQuit");
      if (!reply) return true;
      const error = failure(reply.answer);
      if (error) throw error;
      return reply.answer;
    };
  updater = new UpdateDriver(
    peer.client,
    ports as unknown as InstalledUpdaterPorts,
  );

  // What the recording has and the driver does not send: a command Go would
  // ignore or refuse, and progress the driver drops.
  const skippable = (kind: string, method: string) => {
    const state = peer.state as { initializing: boolean } | undefined;
    return (
      kind === "progress" ||
      // The close that drains is always sent, and only once.
      (method === "close" && closes > 1) ||
      (method !== "close" &&
        (closing ||
          (method === "open" && started) ||
          (method !== "open" && (!state || state.initializing === true)) ||
          ((method === "automatic" || method === "onquit") &&
            (peer.waits("automatic") ||
              peer.waits("onquit") ||
              updater.automaticUpdatePreference().status === "unknown" ||
              updater.installOnQuitPreference().status === "unknown"))))
    );
  };

  const drain = async (label: string) => {
    for (;;) {
      await settle();
      const [kind, name] = peer.queue[0] ?? [];
      if (kind !== "send" && kind !== "progress") break;
      const method = String(name);
      if (skippable(kind, method)) {
        peer.queue.shift();
        // Go's reply to it goes too, or it would end an earlier command.
        const reply =
          kind === "send"
            ? peer.queue.findIndex(
                (event) => event[0] === "done" && event[1] === method,
              )
            : -1;
        if (reply >= 0) peer.queue.splice(reply, 1);
        peer.advance();
        continue;
      }
      // An ordered command waits for the earlier one's reply, which the real
      // adapter gives as pending once the request's deadline passes.
      const earlier =
        kind === "send" && ordered.includes(method)
          ? ordered.find((name) => peer.waits(name))
          : undefined;
      expect(earlier, `${label}: ${method} not sent`).toBeDefined();
      simulated = true;
      peer.pending.get(earlier!)!.shift()!(
        outcome({ status: "unknown", code: "update_command_pending" }),
      );
    }
    if (simulated)
      for (let poll = 0; poll < 3; poll++) {
        await vi.advanceTimersByTimeAsync(500);
        await settle();
      }
    expect(peer.queue, `${label}: unconsumed exchange`).toStrictEqual([]);
  };

  return async (raw: Step, label: string) => {
    const step = resolve(raw) as Step & Command;
    calls = [];
    done = [];
    replies = structuredClone(step.reply ?? {});
    if (step.at !== undefined) now = step.at;
    unreadable = step.clock === "unreadable";
    peer.queue = [...(steps?.[index++] ?? [])];

    if (step.do !== undefined) issue(step);
    else if (step.answer !== undefined) {
      const waiting = held.get(step.answer)?.shift();
      expect(waiting, `${label}: unanswered ${step.answer}`).toBeDefined();
      const error = failure(step.with);
      if (error) waiting!.reject(error);
      else waiting!.resolve(settled(step.answer, step.with));
    } else if (step.progress !== undefined) {
      expect(progress, `${label}: a download call`).toBeDefined();
      progress!(step.progress as never);
    }
    peer.advance();
    await drain(label);

    const view = json(updater.snapshot());
    expect(calls, `${label}: calls`).toStrictEqual(step.calls);
    expect(view, `${label}: view`).toStrictEqual(step.view);
    expect(
      InstalledUpdateViewSchema.safeParse(view).success,
      `${label}: view is a public view`,
    ).toBe(true);
    const sorted = (list: unknown[]) => list.map(canonical).sort();
    expect(sorted(done), `${label}: done`).toStrictEqual(
      sorted(step.done ?? []),
    );
    if (step.handoffSafe !== undefined)
      expect(updater.ownerHandoffSafe(), `${label}: handoffSafe`).toBe(
        step.handoffSafe,
      );
    if (step.quit !== undefined)
      expect(updater.normalQuitUpdateState(), `${label}: quit`).toStrictEqual(
        step.quit,
      );
    expect(
      Object.values(replies).flat(),
      `${label}: unused replies`,
    ).toStrictEqual([]);
    expect(peer.unrecorded(), `${label}: unrecorded requests`).toStrictEqual(
      [],
    );
  };
}

describe("release updater scenario table through the driver", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  const rows = table.cases.filter((row) => !differing.includes(row.name));

  it.each(rows)("$name", async (row) => {
    const given = row.given === undefined ? null : table.givens[row.given];
    const steps = recorded.rows[row.name];
    // Nothing crosses the pipe before initialize, so such a row has no record.
    const all = [...(given?.steps ?? []), ...row.steps];
    if (!steps) expect(all[0]?.do).not.toBe("initialize");
    const run = harness(given?.ports ?? row.ports ?? [], steps);
    for (const [index, step] of all.entries()) await run(step, `step ${index}`);
  });

  // The rows below compare every view with the one the TypeScript class gives
  // for them, so parity holds in each state only if the rows reach it.
  it("reaches every state the renderer can show", () => {
    const views = table.cases
      .filter((row) => !differing.includes(row.name))
      .flatMap((row) => [
        ...(row.given ? table.givens[row.given]!.steps : []),
        ...row.steps,
      ])
      .map((step) => resolve(step.view) as Fields);
    const seen = (read: (view: Fields) => unknown) =>
      [...new Set(views.map(read).filter((value) => value !== undefined))]
        .map(String)
        .sort();
    const nested = (name: string, field: string) => (view: Fields) =>
      (view[name] as Fields | undefined)?.[field];
    expect(seen((view) => view.phase)).toStrictEqual([
      "applying",
      "available",
      "checking",
      "downloading",
      "failed",
      "idle",
      "ready",
    ]);
    expect(seen(nested("progress", "stage"))).toStrictEqual([
      "transferring",
      "verifying",
    ]);
    expect(seen(nested("notice", "seen"))).toStrictEqual(["false", "true"]);
    for (const choice of [
      "automaticUpdatePreference",
      "installOnQuitPreference",
    ])
      expect(seen(nested(choice, "status"))).toStrictEqual([
        "blocked",
        "confirmed",
        "unknown",
      ]);
  });

  it("names only rows that exist as differing or recorded", () => {
    const names = table.cases.map((row) => row.name);
    for (const name of differing) expect(names).toContain(name);
    for (const name of Object.keys(recorded.rows))
      expect(names).toContain(name);
  });
});

// --- the channel, which the table cannot lose ---

type Request = {
  method: string;
  body: Fields;
  timeoutMs: number;
  operationId: string | undefined;
  reply(value: Outcome): void;
  fail(error: Error): void;
};

const hex = (digit: string) => digit.repeat(64);
const named = {
  handle: "stage-a",
  version: "2.0.0",
  buildId: hex("a"),
  archiveSha256: hex("b"),
  artifactSha256: hex("c"),
};
const ready = {
  handle: named.handle,
  manifest: {
    version: named.version,
    buildId: named.buildId,
    archiveSha256: named.archiveSha256,
    artifactSha256: named.artifactSha256,
  },
};
const atRest = (value: Fields = {}): Fields => ({
  initializing: false,
  view: { phase: "idle" },
  quit: { status: "idle" },
  handoffSafe: true,
  pending: 0,
  lost: false,
  ...value,
});
const lostChannel = outcome({
  status: "unavailable",
  code: "update_unavailable",
});
const closeUnconfirmed = outcome({
  status: "unknown",
  code: "update_close_unconfirmed",
});
const commandPending = outcome({
  status: "unknown",
  code: "update_command_pending",
});

/** A pipe the test answers by hand; status gives `state`. */
function pipe(chosen: Fields = {}) {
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

const off = { status: "confirmed", enabled: false } as const;
const quitOff = { ...off, scope: "install-on-normal-quit" } as const;
const choices = {
  heldAutomaticUpdatePreference: off,
  heldInstallOnQuitPreference: quitOff,
};

const noRelease = {
  ok: true,
  release: null,
  declinedBuildId: null,
  choices: { skippedVersion: null, deferredVersion: null },
} as const;

describe("release update driver over a pipe", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("reads before the first state what a new updater gives", () => {
    const wire = pipe();
    const today = new InstalledUpdater(
      decidedPorts(wire.ports as unknown as InstalledUpdaterPorts),
    );
    expect(wire.driver.snapshot()).toStrictEqual(today.snapshot());
    expect(wire.driver.ownerHandoffSafe()).toBe(today.ownerHandoffSafe());
    expect(wire.driver.automaticUpdatePreference()).toStrictEqual(
      today.automaticUpdatePreference(),
    );
    expect(wire.driver.installOnQuitPreference()).toStrictEqual(
      today.installOnQuitPreference(),
    );
    expect(wire.driver.normalQuitUpdateState()).toStrictEqual(
      today.normalQuitUpdateState(),
    );
    const bare = {
      publish() {},
      cancelPending() {},
    } as unknown as InstalledUpdaterPorts;
    expect(new UpdateDriver(wire.client, bare).snapshot()).toStrictEqual(
      new InstalledUpdater(decidedPorts(bare)).snapshot(),
    );
  });

  it("keeps every wire deadline within 15 s and waits longer for the reply", async () => {
    const wire = pipe();
    await wire.ready(choices);
    void wire.driver.download("legacy");
    await settle();
    for (const request of wire.log) {
      expect(request.timeoutMs).toBeLessThanOrEqual(30_000);
      if (request.body.deadlineMillis === undefined) continue;
      const wait = Number(request.body.deadlineMillis) - Date.now();
      expect(wait).toBeLessThanOrEqual(15_000);
      expect(request.timeoutMs).toBeGreaterThan(wait);
    }
  });

  // What each port answers when it does what it was asked.
  const given: Record<string, unknown> = {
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

  const choice = (status: string, code: string) => ({
    status,
    enabled: false,
    code,
  });
  const failed = (code: string, recoveryRequired = true) => ({
    phase: "failed",
    code,
    recoveryRequired,
  });
  const offered = { phase: "available", version: "2.0.0", deferred: false };
  const noticeLost = {
    notice: {
      key: "unconfirmed",
      seen: false,
      blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN",
    },
  };
  const restart = { phase: "unavailable", code: "UPDATE_RESTART_REQUIRED" };
  const reads = [
    "discover",
    "readAutomaticUpdatePreference",
    "readInstallOnQuitPreference",
  ];
  const unknownHandoff = failed("UPDATE_HANDOFF_UNKNOWN");
  const staging = failed("UPDATE_STAGING_OUTCOME_UNKNOWN");
  const lostAt: [string, string, Fields, Fields][] = [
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

  // What Go publishes before it asks for an effect.
  const announcements: Record<string, Fields> = {
    discover: { phase: "checking" },
    download: { phase: "downloading" },
    prepareLocal: { phase: "downloading" },
    retain: { phase: "downloading" },
    restart: { phase: "applying", version: "2.0.0" },
    notice: offered,
    noticeSeen: offered,
    noticeFailureResolved: offered,
  };

  // Every command of the owner, and what it must meet once nothing takes it.
  async function refusesTheOwner(driver: UpdateDriver) {
    const commands: Record<string, () => Promise<void>> = {
      check: () => driver.check(true),
      manualCheck: () => driver.manualCheck(),
      download: () => driver.download("legacy"),
      skip: () => driver.skip("legacy"),
      later: () => driver.later("legacy"),
      prepareLocal: () => driver.prepareLocal(),
      restart: () => driver.restart(),
      restartConfirmed: () => driver.restartConfirmed("2.0.0"),
      acknowledgeNotice: () => driver.acknowledgeNotice("version:2.0.0"),
    };
    for (const [name, command] of Object.entries(commands))
      await expect(command(), name).rejects.toMatchObject({
        state: "refused",
        code: "UPDATE_RESTART_REQUIRED",
      });
    const refused = { status: "refused", code: "UPDATE_RESTART_REQUIRED" };
    expect(await driver.setAutomaticUpdatePreference(true)).toEqual(refused);
    expect(await driver.setInstallOnQuitPreference(true)).toEqual(refused);
    // The timer asks for nobody.
    await driver.scheduledCheck();
  }

  it.each(lostAt)(
    "says what a channel lost during %s left, refuses the owner and sends nothing again",
    async (kind, port, fields, expected) => {
      let finish!: (value: unknown) => void;
      const wire = pipe();
      wire.ports[port]!.mockImplementation(
        () =>
          new Promise((resolve) => {
            finish = resolve;
          }),
      );
      wire.ports.recover!.mockImplementationOnce(async () => ({
        ok: true,
        update: ready,
      }));
      await wire.ready(choices);
      // The driver learns the package Go later names.
      await wire.effect({ effect: "1", kind: "recover" });
      await wire.answered("1");
      const announced = announcements[kind];
      if (announced) {
        wire.state = atRest({ ...choices, view: announced });
        await wire.effect({ effect: "2", kind: "publish", view: announced });
        await wire.answered("2");
      }
      await wire.effect({ effect: "3", kind, ...fields });
      expect(wire.ports[port]).toHaveBeenCalled();

      await wire.lose();
      const view = wire.driver.snapshot() as Fields;
      expect(view).toMatchObject(expected);
      expect(wire.ports.publish).toHaveBeenLastCalledWith(view);
      expect(wire.driver.ownerHandoffSafe()).toBe(reads.includes(kind));
      expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);

      const requests = wire.log.length;
      finish?.({ ok: true });
      await refusesTheOwner(wire.driver);
      await settle();
      await vi.advanceTimersByTimeAsync(60_000);
      expect(wire.log).toHaveLength(requests);
      expect(wire.driver.snapshot()).toStrictEqual(view);
      const quitting = wire.driver.close();
      if (reads.includes(kind)) await quitting;
      else
        await expect(quitting).rejects.toThrow("UPDATE_NOTICE_OUTCOME_UNKNOWN");
      expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    },
  );

  // The package stays offered beside its lost notice, so the view alone would
  // settle the command as applied.
  it("refuses a command that was under way when only a notice was lost", async () => {
    const wire = pipe();
    await wire.ready({ ...choices, view: offered });
    await wire.effect({ effect: "1", kind: "noticeSeen", key: "k" });
    const download = wire.driver.download("legacy");
    const scheduled = wire.driver.scheduledCheck();
    const refused = expect(download).rejects.toMatchObject({
      code: "UPDATE_RESTART_REQUIRED",
    });
    // What became of the mark is shown, so this one is not refused.
    const seen = wire.driver.acknowledgeNotice("k");
    await wire.lose();
    await refused;
    await scheduled;
    await seen;
    expect(wire.driver.snapshot()).toMatchObject({ ...offered, ...noticeLost });
  });

  // No view of this phase can hold the notice; the Quit still says it.
  it("confirms no Quit after a notice lost at rest", async () => {
    let finish!: (value: unknown) => void;
    const wire = pipe({
      noticeFailureResolved: vi.fn(
        () => new Promise((resolve) => (finish = resolve)),
      ),
    });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "noticeFailureResolved" });
    await wire.lose();
    expect(wire.driver.snapshot()).toMatchObject(restart);
    expect(wire.driver.ownerHandoffSafe()).toBe(false);
    const rejected = expect(wire.driver.close()).rejects.toThrow(
      "UPDATE_NOTICE_OUTCOME_UNKNOWN",
    );
    finish({ ok: true });
    await rejected;
  });

  it.each(lostAt)(
    "performs %s once when the reply to its answer is lost",
    async (kind, port, fields) => {
      const wire = pipe();
      wire.ports.recover!.mockImplementationOnce(async () => ({
        ok: true,
        update: ready,
      }));
      await wire.ready(choices);
      await wire.effect({ effect: "1", kind: "recover" });
      await wire.answered("1");
      const before = wire.ports[port]!.mock.calls.length;
      wire.ports[port]!.mockImplementation(async () => given[port]);
      const effect = {
        effect: "3",
        kind,
        ...(kind === "notice" ? { view: offered } : {}),
        ...(kind.startsWith("write") ? { enabled: true } : {}),
        ...fields,
      };
      await wire.effect(effect);
      const answer = await wire.take("answer");
      expect(answer.body.body).not.toStrictEqual({ result: "lost" });
      const next = await wire.take("next");
      answer.fail(new BridgeError("unknown", "response_timeout"));
      await settle();
      const requests = wire.log.length;
      // Go may still have the effect: it is not performed or answered again.
      next.reply(ok({ effect }));
      await vi.advanceTimersByTimeAsync(60_000);
      expect(wire.ports[port]!.mock.calls).toHaveLength(before + 1);
      expect(wire.sent("answer")).toHaveLength(2);
      expect(wire.log).toHaveLength(requests);
    },
  );

  const retained = { phase: "ready", version: "2.0.0", deferred: false };

  // A driver that holds the package and shows it ready.
  async function holding(chosen: Fields = {}) {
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

  it.each(["the ready package stays", "the ready package is replaced"])(
    "names a lost local import as its own after its announcement, when %s",
    async (how) => {
      const wire = how.endsWith("replaced") ? await holding() : pipe();
      if (!how.endsWith("replaced")) await wire.ready(choices);
      await wire.publish("3", { phase: "downloading" });
      await wire.effect({ effect: "4", kind: "prepareLocal" });
      await wire.lose();
      expect(wire.driver.snapshot()).toMatchObject(
        failed("UPDATE_LOCAL_IMPORT_UNKNOWN"),
      );
    },
  );

  it("names a lost retention of an import as the import", async () => {
    const wire = pipe({
      prepareLocal: vi.fn(async () => ({ ok: true, update: ready })),
    });
    await wire.ready(choices);
    // The command that asked for the import is still out.
    void wire.driver.prepareLocal();
    await wire.publish("1", { phase: "downloading" });
    await wire.effect({ effect: "2", kind: "prepareLocal" });
    await wire.answered("2");
    await wire.effect({ effect: "3", kind: "retain", package: named });
    await wire.lose();
    expect(wire.driver.snapshot()).toMatchObject(
      failed("UPDATE_LOCAL_IMPORT_UNKNOWN"),
    );
  });

  // No core, a refused open, or an engine that died before it asked anything.
  it("asks only for a restart where Go never asked for an effect", async () => {
    const wire = pipe();
    const initialized = wire.driver.initialize();
    (await wire.take("open")).reply(lostChannel);
    await initialized;
    await settle();
    expect(wire.driver.snapshot()).toMatchObject({
      phase: "unavailable",
      code: "UPDATE_RESTART_REQUIRED",
    });
    expect(wire.ports.publish).toHaveBeenLastCalledWith(wire.driver.snapshot());
    expect(wire.ports.recover).not.toHaveBeenCalled();
    // A window opened now binds to that view, and a Quit waits for nothing.
    expect(wire.driver.ownerHandoffSafe()).toBe(true);
    await refusesTheOwner(wire.driver);
    expect(wire.sent("check")).toHaveLength(0);
    await wire.driver.close();
  });

  it("performs nothing handed out in the turn the channel was lost", async () => {
    const wire = await holding();
    const next = await wire.take("next");
    void wire.driver.check(true);
    const check = await wire.take("check");
    check.reply(lostChannel);
    next.reply(
      ok({ effect: { effect: "3", kind: "restart", package: named } }),
    );
    await settle();
    expect(wire.ports.restart).not.toHaveBeenCalled();
    // Nothing is unknown: the ready package is simply out of reach.
    expect(wire.driver.snapshot()).toMatchObject({
      phase: "unavailable",
      code: "UPDATE_RESTART_REQUIRED",
    });
    expect(wire.sent("answer")).toHaveLength(2);
  });

  const applying = { phase: "applying", version: "2.0.0" };

  // The helper accepted, and the channel is lost before or after Go took that.
  const handoffs: [string, Fields, Fields][] = [
    ["restart", { package: named }, applying],
    ["applyOnQuit", { package: named, deadlineAt: "5000" }, retained],
  ];

  async function accepting(kind: string, fields: Fields, shown: Fields) {
    const wire = await holding({
      [kind]: vi.fn(async () => ({ status: "accepted" })),
    });
    if (shown !== retained) await wire.publish("3", shown);
    const receipt =
      kind === "applyOnQuit"
        ? wire.driver.applyOnNormalQuit({
            kind: "ordinary-quit",
            deadlineAt: 5_000,
          })
        : null;
    await wire.effect({ effect: "4", kind, ...fields });
    const answer = await wire.take("answer");
    expect(answer.body.body).toStrictEqual({ result: "accepted" });
    return { wire, answer, receipt };
  }

  it.each(handoffs)(
    "leaves an accepted %s unknown when Go has not taken it",
    async (kind, fields, shown) => {
      const { wire, receipt } = await accepting(kind, fields, shown);
      await wire.lose();
      expect(wire.driver.snapshot()).toMatchObject(unknownHandoff);
      if (receipt)
        await expect(receipt).resolves.toStrictEqual({
          status: "unknown",
          code: "UPDATE_QUIT_OUTCOME_UNKNOWN",
        });
    },
  );

  it.each(handoffs)(
    "keeps an accepted %s applying once Go took it",
    async (kind, fields, shown) => {
      const { wire, answer } = await accepting(kind, fields, shown);
      // Lost before anything Go shows after the answer arrives.
      wire.silent = true;
      answer.reply(ok());
      await settle();
      await wire.lose();
      expect(wire.driver.snapshot()).toMatchObject(applying);
    },
  );

  it("does not take an answer acknowledged in the turn the channel was lost", async () => {
    const { wire, answer } = await accepting(
      "applyOnQuit",
      { package: named, deadlineAt: "5000" },
      retained,
    );
    (await wire.take("next")).reply(lostChannel);
    answer.reply(ok());
    await settle();
    expect(wire.driver.snapshot()).toMatchObject(unknownHandoff);
  });

  it.each(Object.keys(named))(
    "answers lost, without asking the port, a package of another %s",
    async (field) => {
      const wire = await holding();
      const other = field === "version" ? "3.0.0" : hex("d");
      await wire.effect({
        effect: "3",
        kind: "restart",
        package: { ...named, [field]: other },
      });
      expect(await wire.answered("3")).toStrictEqual({ result: "lost" });
      expect(wire.ports.restart).not.toHaveBeenCalled();
    },
  );

  const refusedForBackpressure = outcome({
    status: "unavailable",
    code: "handler_backpressure",
  });

  it("keeps asking for effects through backpressure", async () => {
    const skip = vi.fn(async () => ({ ok: true }));
    const wire = pipe({ skip });
    await wire.ready(choices);
    for (let refusal = 0; refusal < 10; refusal++) {
      (await wire.take("next")).reply(refusedForBackpressure);
      await vi.advanceTimersByTimeAsync(1_000);
    }
    await wire.effect({ effect: "1", kind: "skip", buildId: hex("a") });
    expect(skip).toHaveBeenCalledTimes(1);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  // Go refuses a deadline that has passed or lies further than 15 s ahead, so
  // an attempt that reused the first one would end the driver.
  it("gives each attempt after backpressure its own deadline", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const inTime = (request: Request) => {
      const wait = Number(request.body.deadlineMillis) - Date.now();
      return wait > 0 && wait <= 15_000;
    };
    for (const started = Date.now(); Date.now() - started <= 14_000;) {
      const request = await wire.take("next");
      request.reply(
        inTime(request)
          ? outcome({ status: "unavailable", code: "handler_backpressure" })
          : outcome({ status: "refused", code: "invalid_request" }),
      );
      await vi.advanceTimersByTimeAsync(1_000);
    }
    expect(inTime(await wire.take("next"))).toBe(true);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  it("keeps sending an answer through backpressure", async () => {
    const wire = pipe({ skip: vi.fn(async () => ({ ok: true })) });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "skip", buildId: hex("a") });
    for (let refusal = 0; refusal < 10; refusal++) {
      (await wire.take("answer")).reply(refusedForBackpressure);
      await vi.advanceTimersByTimeAsync(1_000);
    }
    await wire.answered("1");
    expect(wire.sent("answer")).toHaveLength(11);
    expect(wire.ports.skip).toHaveBeenCalledTimes(1);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  it("stops asking through backpressure once it has closed", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const next = await wire.take("next");
    const closing = wire.driver.close();
    (await wire.take("close")).reply(ok());
    await closing;
    next.reply(refusedForBackpressure);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(wire.sent("next")).toHaveLength(1);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  it("asks for a restart when a publication's answer is lost", async () => {
    const wire = pipe();
    await wire.ready(choices);
    wire.state = atRest({ ...choices, view: offered });
    await wire.effect({ effect: "1", kind: "publish", view: offered });
    const answer = await wire.take("answer");
    answer.fail(new Error("pipe closed"));
    await settle();
    expect(wire.driver.snapshot()).toMatchObject({
      phase: "unavailable",
      code: "UPDATE_RESTART_REQUIRED",
    });
    expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    expect(wire.sent("answer")).toHaveLength(1);
  });

  it("performs an effect Go hands out twice only once", async () => {
    const skip = vi.fn(async () => ({ ok: true }));
    const wire = pipe({ skip });
    await wire.ready(choices);
    const effect = { effect: "1", kind: "skip", buildId: hex("a") };
    await wire.effect(effect);
    await wire.effect(effect);
    await wire.answered("1");
    await wire.effect(effect);
    expect(skip).toHaveBeenCalledTimes(1);
    expect(wire.sent("answer")).toHaveLength(1);
  });

  it("goes on when Go no longer awaits an answered effect", async () => {
    const skip = vi.fn(async () => ({ ok: true }));
    const wire = pipe({ skip });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "skip", buildId: hex("a") });
    (await wire.take("answer")).reply(
      outcome({ status: "refused", code: "update_effect_not_outstanding" }),
    );
    await settle();
    await wire.effect({ effect: "2", kind: "skip", buildId: hex("a") });
    await wire.answered("2");
    expect(skip).toHaveBeenCalledTimes(2);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  it("ends when an answer is refused, and sends it once", async () => {
    const skip = vi.fn(async () => ({ ok: true }));
    const wire = pipe({ skip });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "skip", buildId: hex("a") });
    (await wire.take("answer")).reply(
      outcome({ status: "refused", code: "update_answer_mismatched" }),
    );
    await settle();
    expect(wire.driver.snapshot()).toMatchObject(
      failed("UPDATE_SKIP_OUTCOME_UNKNOWN"),
    );
    expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(wire.sent("answer")).toHaveLength(1);
  });

  it("answers lost for a port that throws or gives what the wire refuses", async () => {
    const wire = pipe({
      skip: vi.fn(async () => {
        throw new Error("disk");
      }),
      defer: vi.fn(async () => ({ ok: false, code: "not a code" })),
      discover: vi.fn(async () => ({
        ...noRelease,
        release: { version: "2.0.0", buildId: "short" },
      })),
    });
    await wire.ready(choices);
    for (const [effect, kind] of [
      ["1", "skip"],
      ["2", "defer"],
      ["3", "discover"],
    ]) {
      await wire.effect({ effect, kind, buildId: hex("a") });
      expect(await wire.answered(effect!)).toStrictEqual({ result: "lost" });
    }
  });

  // The facts go as they are: a skipped release, a declined build and a record
  // that cannot be read are Go's to judge.
  it.each([
    [noRelease, { available: false, choices: { read: true } }],
    [
      {
        ...noRelease,
        release: { version: "2.0.0", buildId: hex("a"), notes: "New" },
        declinedBuildId: hex("d"),
        choices: { skippedVersion: "2.0.0", deferredVersion: "1.9.0" },
      },
      {
        available: true,
        version: "2.0.0",
        buildId: hex("a"),
        notes: "New",
        declinedBuildId: hex("d"),
        choices: {
          read: true,
          skippedVersion: "2.0.0",
          deferredVersion: "1.9.0",
        },
      },
    ],
    [
      { ...noRelease, choices: null },
      { available: false, choices: { read: false } },
    ],
  ])("gives Go what a search found, undecided: %#", async (given, found) => {
    const wire = pipe({ discover: vi.fn(async () => given) });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "discover" });
    expect(await wire.answered("1")).toStrictEqual({ result: "found", found });
  });

  it.each([
    [true, "required"],
    [false, "not-required"],
    [undefined, "unstated"],
  ])("says a known failure's recovery %s as %s", async (said, recovery) => {
    const wire = pipe({
      discover: vi.fn(async () => ({
        ok: false,
        code: "UPDATE_NETWORK_FAILURE",
        ...(said === undefined ? {} : { recoveryRequired: said }),
      })),
    });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "discover" });
    expect(await wire.answered("1")).toStrictEqual({
      result: "refused",
      code: "UPDATE_NETWORK_FAILURE",
      recovery,
    });
  });

  it.each([
    ["discover", 1_900_000_600_000, { retryAt: "1900000600000" }],
    ["download", 1_900_000_600_000, { retryAt: "1900000600000" }],
    // The refusal is known; only a time no clock can hold is left out.
    ["discover", 0.5, {}],
    ["download", -1, {}],
  ])("says when a refused %s may be asked again, %d", async (kind, at, end) => {
    const wire = pipe({
      [kind]: vi.fn(async () => ({
        ok: false,
        code: "UPDATE_RATE_LIMITED",
        retryAt: at,
      })),
    });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind });
    expect(await wire.answered("1")).toStrictEqual({
      result: "refused",
      code: "UPDATE_RATE_LIMITED",
      recovery: "unstated",
      ...end,
    });
  });

  it("no longer says that a ready package installs by itself once Go is lost", async () => {
    const wire = pipe();
    await wire.ready(choices);
    await wire.publish("1", { ...readyView, installsByItself: true });
    expect(wire.driver.snapshot()).toMatchObject({ installsByItself: true });
    // The notice is out, so the package stays shown.
    await wire.effect({ effect: "2", kind: "noticeSeen", key: "k" });
    await wire.lose();
    expect(wire.driver.snapshot()).toMatchObject({
      ...readyView,
      ...noticeLost,
    });
    expect(wire.driver.snapshot()).not.toHaveProperty("installsByItself");
  });

  it("watches a pending command and never sends it again", async () => {
    const wire = pipe();
    await wire.ready(choices);
    let ended = false;
    void wire.driver.download("legacy").then(() => {
      ended = true;
    });
    const request = await wire.take("download");
    wire.state = atRest({ view: { phase: "downloading" } });
    request.reply(commandPending);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(ended).toBe(false);
    wire.state = atRest({ view: { phase: "ready", version: "2.0.0" } });
    await vi.advanceTimersByTimeAsync(2_000);
    expect(ended).toBe(true);
    expect(wire.sent("download")).toHaveLength(1);
    expect(wire.driver.snapshot()).toMatchObject({ phase: "ready" });
  });

  it.each(["download", "skip", "later"] as const)(
    "carries the displayed offer through %s even after replacement",
    async (kind) => {
      const wire = pipe();
      const shown = {
        phase: "available",
        version: "2.0.0",
        deferred: false,
        offer: "owner.1",
      };
      await wire.ready({ ...choices, view: shown });
      const first = wire.driver.snapshot();
      if (first.phase !== "available" || !first.offer)
        throw new Error("missing offer");
      await wire.publish("1", { ...shown, offer: "owner.2" });
      expect(wire.driver.snapshot()).toMatchObject({ offer: "owner.2" });
      const sent = wire.driver[kind](first.offer);
      const request = await wire.take(kind);
      expect(request.body.offer).toBe("owner.1");
      request.reply(ok());
      await sent;
      expect(wire.sent(kind)).toHaveLength(1);
    },
  );

  it("ends a pending command once closing, whatever the view shows", async () => {
    const wire = pipe();
    await wire.ready(choices);
    let ended = false;
    void wire.driver.check(true).then(() => {
      ended = true;
    });
    const request = await wire.take("check");
    wire.state = atRest({ view: { phase: "checking" } });
    request.reply(commandPending);
    void wire.driver.close();
    (await wire.take("close")).reply(ok());
    await vi.advanceTimersByTimeAsync(2_000);
    expect(ended).toBe(true);
    expect(wire.sent("check")).toHaveLength(1);
  });

  it.each([
    outcome({ status: "unavailable", code: "handler_backpressure" }),
    new RequestNotSentError("backpressure"),
  ])("sends a command refused for backpressure again, %#", async (refusal) => {
    const wire = pipe();
    await wire.ready(choices);
    const refuse = async () => {
      const request = await wire.take("download");
      if (refusal instanceof Error) request.fail(refusal);
      else request.reply(refusal);
      await vi.advanceTimersByTimeAsync(1_000);
    };
    void wire.driver.download("legacy");
    await refuse();
    await refuse();
    (await wire.take("download")).reply(ok());
    await settle();
    expect(wire.sent("download")).toHaveLength(3);

    let ended = false;
    void wire.driver.download("legacy").then(() => {
      ended = true;
    });
    for (let attempt = 0; attempt < 5; attempt++) await refuse();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(ended).toBe(true);
    expect(wire.sent("download")).toHaveLength(8);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  it("sends ordered commands one after another's reply", async () => {
    const wire = pipe();
    await wire.ready(choices);
    void wire.driver.download("legacy");
    void wire.driver.later("legacy");
    void wire.driver.check(true);
    const first = await wire.take("download");
    await wire.take("check");
    expect(wire.sent("later")).toHaveLength(0);
    first.reply(ok());
    await wire.take("later");
  });

  it("does not hold a cancel or a publication behind a download", async () => {
    let finish!: (value: unknown) => void;
    const download = vi.fn(
      () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    );
    const wire = pipe({ download });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "download" });
    await wire.effect({ kind: "cancelPending" });
    await wire.effect({ effect: "2", kind: "publish", view: offered });
    expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    expect(wire.ports.publish).toHaveBeenCalledTimes(1);
    await wire.answered("2");
    finish({ ok: false, code: "UPDATE_DOWNLOAD_CANCELLED" });
    expect(await wire.answered("1")).toMatchObject({ result: "refused" });
  });

  it("keeps one progress request out, sends the newest and then answers", async () => {
    let report!: (value: unknown) => void;
    let finish!: (value: unknown) => void;
    const download = vi.fn(
      (_build: string, progress: (value: unknown) => void) =>
        new Promise((resolve) => {
          report = progress;
          finish = resolve;
        }),
    );
    const wire = pipe({ download });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "download" });
    const bytes = (receivedBytes: number) =>
      report({ stage: "transferring", receivedBytes, totalBytes: 10 });
    bytes(1);
    bytes(2);
    bytes(3);
    expect(wire.sent("progress")).toHaveLength(1);
    (await wire.take("progress")).reply(ok());
    const newest = await wire.take("progress");
    expect(newest.body.receivedBytes).toBe("3");
    bytes(4);
    // Neither a count that goes back nor another total is sent.
    bytes(2);
    report({ stage: "transferring", receivedBytes: 5, totalBytes: 11 });
    finish({ ok: false, code: "UPDATE_DOWNLOAD_INTERRUPTED" });
    await settle();
    expect(wire.sent("answer")).toHaveLength(0);
    newest.reply(ok());
    const last = await wire.take("progress");
    expect(last.body.receivedBytes).toBe("4");
    expect(wire.sent("answer")).toHaveLength(0);
    last.reply(ok());
    await wire.answered("1");
    bytes(6);
    expect(wire.sent("progress")).toHaveLength(3);
  });

  it("joins a close by asking again, once for every caller", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const closing = wire.driver.close();
    expect(wire.driver.close()).toBe(closing);
    (await wire.take("close")).reply(commandPending);
    await vi.advanceTimersByTimeAsync(100);
    (await wire.take("close")).reply(ok());
    await closing;
    expect(wire.sent("close")).toHaveLength(2);
  });

  it("rejects a close Go did not confirm", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const closing = wire.driver.close();
    const rejected = expect(closing).rejects.toThrow(
      "UPDATE_NOTICE_OUTCOME_UNKNOWN",
    );
    (await wire.take("close")).reply(closeUnconfirmed);
    await rejected;
  });

  // Each of these is what Quit can find under way. The close must not end
  // before the port did, or the core goes before the answer reaches Go and the
  // process before a choice is written.
  it.each([
    ["a check", { kind: "discover" }, "discover"],
    ["a download", { kind: "download" }, "download"],
    [
      "a consent write",
      { kind: "writeAutomaticUpdatePreference", enabled: true },
      "writeAutomaticUpdatePreference",
    ],
    [
      "an apply",
      { kind: "applyOnQuit", package: named, deadlineAt: "5000" },
      "applyOnQuit",
    ],
  ] as const)(
    "waits on close for %s under way and answers it",
    async (_stage, effect, port) => {
      const wire = pipe();
      let finish!: (value: unknown) => void;
      wire.ports.recover!.mockImplementationOnce(async () => ({
        ok: true,
        update: ready,
      }));
      await wire.ready(choices);
      await wire.effect({ effect: "1", kind: "recover" });
      await wire.answered("1");
      wire.ports[port]!.mockImplementation(
        () =>
          new Promise((resolve) => {
            finish = resolve;
          }),
      );
      await wire.effect({ effect: "3", ...effect });
      let closed = false;
      const closing = wire.driver.close().then(() => {
        closed = true;
      });
      (await wire.take("close")).reply(ok());
      await settle();
      expect(closed).toBe(false);
      expect(wire.sent("answer")).toHaveLength(1);
      finish(given[port]);
      await wire.answered("3");
      await closing;
      expect(wire.ports[port]).toHaveBeenCalledOnce();
    },
  );

  it("confirms nothing after a notice write it abandoned", async () => {
    const wire = pipe({
      noticeSeen: vi.fn(async () => {
        throw new UpdateNoticeTimeoutError();
      }),
    });
    await wire.ready(choices);
    expect(wire.driver.ownerHandoffSafe()).toBe(true);
    await wire.effect({ effect: "1", kind: "noticeSeen", key: "k" });
    expect(await wire.answered("1")).toStrictEqual({ result: "lost" });
    expect(wire.driver.ownerHandoffSafe()).toBe(false);
    const closing = wire.driver.close();
    const rejected = expect(closing).rejects.toThrow(
      "UPDATE_NOTICE_OUTCOME_UNKNOWN",
    );
    (await wire.take("close")).reply(ok());
    await rejected;
  });

  const quit = { kind: "ordinary-quit", deadlineAt: 3_000 } as const;
  const quitUnknown = {
    status: "unknown",
    code: "UPDATE_QUIT_OUTCOME_UNKNOWN",
  };

  it.each(["silent", "pending"])(
    "gives a Quit that is %s at its deadline as unknown",
    async (how) => {
      const wire = pipe();
      await wire.ready(choices);
      let receipt: unknown;
      void wire.driver.applyOnNormalQuit(quit).then((value) => {
        receipt = value;
      });
      if (how === "pending") {
        for (let ask = 0; ask < 3; ask++) {
          (await wire.take("quit")).reply(commandPending);
          await vi.advanceTimersByTimeAsync(100);
        }
      }
      await vi.advanceTimersByTimeAsync(1_999 - (how === "pending" ? 300 : 0));
      expect(receipt).toBeUndefined();
      await vi.advanceTimersByTimeAsync(1);
      expect(receipt).toStrictEqual(quitUnknown);
      expect(wire.driver.normalQuitUpdateState()).toStrictEqual({
        status: "settled",
        deadlineAt: 3_000,
        receipt: quitUnknown,
      });
    },
  );

  const readyView = { phase: "ready", version: "2.0.0", deferred: false };

  // Nothing was under way, so nothing is unknown; but nothing can be asked for
  // either, and a button that does nothing would settle as applied.
  it.each([
    ["idle", { phase: "idle" }],
    ["available", offered],
    ["ready", readyView],
    ["failed", failed("UPDATE_CHECK_FAILED", false)],
  ])("asks for a restart when the core is lost at %s", async (_name, view) => {
    const wire = pipe();
    await wire.ready({ ...choices, view });
    expect(wire.driver.ownerHandoffSafe()).toBe(true);
    await wire.lose();
    expect(wire.driver.snapshot()).toMatchObject(restart);
    expect(wire.ports.publish).toHaveBeenLastCalledWith(wire.driver.snapshot());
    // A window opened now binds to that view.
    expect(wire.driver.ownerHandoffSafe()).toBe(true);
    const requests = wire.log.length;
    await refusesTheOwner(wire.driver);
    expect(wire.driver.snapshot()).toMatchObject(restart);
    expect(wire.log).toHaveLength(requests);
  });

  it.each([
    ["a recovery", failed("UPDATE_VERIFICATION_RECOVERY_REQUIRED")],
    ["an unknown outcome", failed("UPDATE_SKIP_OUTCOME_UNKNOWN", false)],
    [
      "an unknown handoff",
      { ...readyView, blockedBy: "UPDATE_HANDOFF_UNKNOWN" },
    ],
    ["an unknown notice", { ...offered, ...noticeLost }],
  ])("keeps %s that was shown when the core is lost", async (_name, view) => {
    const wire = pipe();
    await wire.ready({ ...choices, view });
    await wire.lose();
    expect(wire.driver.snapshot()).toMatchObject(view);
    expect(wire.driver.ownerHandoffSafe()).toBe(false);
    await refusesTheOwner(wire.driver);
    expect(wire.driver.snapshot()).toMatchObject(view);
  });

  it("gives its ports the core it asks, and then the one that replaced it", async () => {
    const wire = pipe();
    const over = vi.fn();
    wire.driver = new UpdateDriver(
      wire.client,
      wire.ports as unknown as InstalledUpdaterPorts,
      over,
    );
    expect(over.mock.calls).toEqual([[wire.client]]);
    await wire.ready(choices);
    await wire.lose();
    const next = replaced(wire)!;
    expect(over.mock.calls).toEqual([[wire.client], [next.client]]);
  });

  // The driver over the core that replaced the lost one, or null.
  function replaced(wire: ReturnType<typeof pipe>) {
    const next = pipe();
    const driver = wire.driver.successor(next.client);
    if (!driver) return null;
    next.driver = driver;
    return next;
  }

  it("says why a kept update is still here though its restart was asked for", async () => {
    const wire = pipe({
      recover: vi.fn(async () => ({
        ok: true,
        update: ready,
        blockedBy: "UPDATE_HELPER_NOT_STARTED",
      })),
    });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "recover" });
    expect(await wire.answered("1")).toMatchObject({
      result: "restored",
      restored: { package: named, blockedBy: "UPDATE_HELPER_NOT_STARTED" },
    });
  });

  it("begins again over a replaced core from the records, repeating nothing", async () => {
    const wire = pipe({
      recover: vi.fn(async () => ({ ok: true, update: ready })),
    });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "recover" });
    await wire.answered("1");
    await wire.publish("2", readyView);
    const asked = wire.log.length;
    // A core that lives has no successor.
    expect(replaced(wire)).toBeNull();
    await wire.lose();
    expect(wire.driver.snapshot()).toMatchObject(restart);

    const next = replaced(wire)!;
    expect(next.driver.snapshot()).toMatchObject({ phase: "idle" });
    await next.ready(choices);
    await next.effect({ effect: "1", kind: "recover" });
    expect(await next.answered("1")).toMatchObject({
      result: "restored",
      restored: { package: named },
    });
    await next.publish("2", readyView);
    expect(next.driver.snapshot()).toMatchObject(readyView);
    expect(next.driver.ownerHandoffSafe()).toBe(true);
    void next.driver.restart();
    (await next.take("restart")).reply(ok());
    await settle();
    expect(wire.log).toHaveLength(asked);
    expect(wire.ports.recover).toHaveBeenCalledTimes(2);
    // A cancelled transport would serve the next lifetime no more.
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
    expect(replaced(wire)).toBeNull();
  });

  it.each([
    ["idle", { phase: "idle" }],
    ["available", offered],
    ["failed", failed("UPDATE_CHECK_FAILED", false)],
    // The timer passes these by itself, so a next core may as well.
    [
      "ready behind open work",
      { ...readyView, blockedBy: "UPDATE_WORK_PENDING" },
    ],
    [
      "ready behind an unread browser",
      { ...readyView, blockedBy: "UPDATE_BROWSER_STATE_UNKNOWN" },
    ],
  ])("begins again after a core lost at %s", async (_name, view) => {
    const wire = pipe();
    await wire.ready({ ...choices, view });
    await wire.lose();
    expect(replaced(wire)).not.toBeNull();
  });

  it("begins again where the first core never asked for an effect", async () => {
    const wire = pipe();
    const initialized = wire.driver.initialize();
    (await wire.take("open")).reply(lostChannel);
    await initialized;
    const next = replaced(wire)!;
    await next.ready(choices);
    expect(next.driver.snapshot()).toMatchObject({ phase: "idle" });
  });

  it.each(lostAt)(
    "does not begin again after a core lost during %s",
    async (kind, _port, fields) => {
      const wire = await holding();
      const announced = announcements[kind];
      if (announced) await wire.publish("3", announced);
      await wire.effect({ effect: "4", kind, ...fields });
      await wire.lose();
      const view = wire.driver.snapshot();
      expect(replaced(wire)).toBeNull();
      expect(wire.driver.snapshot()).toStrictEqual(view);
      expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    },
  );

  type Wire = ReturnType<typeof pipe>;
  const nothing = async () => undefined;
  const unanswered: [string, Fields, (wire: Wire) => Promise<void>, Fields][] =
    [
      [
        "a command without its reply",
        {},
        async (wire) => {
          void wire.driver.download("legacy");
          await wire.take("download");
        },
        {},
      ],
      [
        "a publication without its reply",
        {},
        async (wire) => {
          await wire.effect({ effect: "1", kind: "publish", view: offered });
          await wire.take("answer");
        },
        {},
      ],
      [
        "an answer that no view shows yet",
        { skip: vi.fn(async () => ({ ok: true })) },
        async (wire) => {
          await wire.effect({ effect: "1", kind: "skip", buildId: hex("a") });
          wire.silent = true;
          await wire.answered("1");
        },
        {},
      ],
      [
        "a notice write that was abandoned",
        {
          noticeSeen: vi.fn(async () => {
            throw new UpdateNoticeTimeoutError();
          }),
        },
        async (wire) => {
          await wire.effect({ effect: "1", kind: "noticeSeen", key: "k" });
          await wire.answered("1");
        },
        {},
      ],
      [
        "a choice whose outcome is unknown",
        {},
        nothing,
        {
          heldAutomaticUpdatePreference: {
            status: "unknown",
            enabled: false,
            code: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
          },
        },
      ],
      [
        "an outcome to reconcile",
        {},
        nothing,
        { view: failed("UPDATE_VERIFICATION_RECOVERY_REQUIRED") },
      ],
      // No record holds the block, so the timer or a Quit would hand the
      // package over once more, unasked.
      ...[
        "UPDATE_HELPER_REFUSED",
        "UPDATE_HELPER_NOT_STARTED",
        "UPDATE_PREPARE_FAILED",
      ].map((blockedBy): (typeof unanswered)[number] => [
        `a final block, ${blockedBy}`,
        {},
        nothing,
        { view: { ...readyView, blockedBy } },
      ]),
      [
        // No record holds it, so the timer would install after all.
        "Later on a ready package",
        {},
        async (wire) => {
          void wire.driver.later("legacy");
          (await wire.take("later")).reply(ok());
          await settle();
        },
        { view: { ...readyView, offer: "legacy" } },
      ],
      [
        "a Quit",
        {},
        async (wire) => {
          void wire.driver.applyOnNormalQuit(quit);
          await wire.take("quit");
        },
        {},
      ],
      [
        "a close",
        {},
        async (wire) => {
          void wire.driver.close().catch(() => undefined);
          await wire.take("close");
        },
        {},
      ],
    ];

  it.each(unanswered)(
    "does not begin again after %s",
    async (_name, chosen, act, state) => {
      const wire = pipe(chosen);
      await wire.ready({ ...choices, ...state });
      await act(wire);
      await wire.lose();
      expect(replaced(wire)).toBeNull();
      expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    },
  );

  // Go held the limit in memory, so the next core learns it from the refusal
  // GitHub gave, not from another request.
  it("asks nothing before the end of a limit the lost core knew", async () => {
    const refusal = {
      ok: false,
      code: "UPDATE_RATE_LIMITED",
      retryAt: 5_000,
    };
    const wire = pipe({ discover: vi.fn(async () => refusal) });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "discover" });
    const said = await wire.answered("1");
    expect(said).toMatchObject({ retryAt: "5000" });
    await wire.publish("2", {
      ...failed("UPDATE_RATE_LIMITED", false),
      retryAt: "5000",
    });
    await wire.lose();

    const next = replaced(wire)!;
    await next.ready(choices);
    wire.ports.now!.mockReturnValue(4_999);
    await next.effect({ effect: "1", kind: "discover" });
    expect(await next.answered("1")).toStrictEqual(said);
    expect(wire.ports.discover).toHaveBeenCalledTimes(1);
    wire.ports.now!.mockReturnValue(5_000);
    await next.effect({ effect: "2", kind: "discover" });
    await next.answered("2");
    expect(wire.ports.discover).toHaveBeenCalledTimes(2);
  });

  it("cancels at its close where no core came after", async () => {
    const wire = pipe();
    await wire.ready(choices);
    await wire.lose();
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
    await wire.driver.close();
    expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    expect(replaced(wire)).toBeNull();
  });

  it("never calls a Quit whose channel was lost skipped", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const receipt = wire.driver.applyOnNormalQuit(quit);
    await wire.take("quit");
    await wire.lose();
    await expect(receipt).resolves.toStrictEqual(quitUnknown);
  });

  const notOpen = outcome({ status: "refused", code: "update_not_open" });
  const closedThere = outcome({
    status: "unavailable",
    code: "update_closed",
  });

  // The order in which an effect passes: the state it moved, the port, the
  // question what Go shows since, its answer, and that question again.
  it("performs an effect before it asks what Go shows, and answers after", async () => {
    const passed: string[] = [];
    const wire = pipe({
      publish: vi.fn(() => {
        passed.push(`publish, safe ${wire.driver.ownerHandoffSafe()}`);
      }),
      skip: vi.fn(async () => {
        passed.push(`skip, safe ${wire.driver.ownerHandoffSafe()}`);
        return { ok: true };
      }),
    });
    await wire.ready(choices);
    expect(wire.driver.ownerHandoffSafe()).toBe(true);
    const request = wire.client.request;
    vi.spyOn(wire.client, "request").mockImplementation((name, ...rest) => {
      passed.push(name.slice("release.update.".length));
      return request(name, ...rest);
    });
    await wire.effect({ effect: "1", kind: "skip", buildId: hex("a") });
    expect(passed).toStrictEqual([
      "skip, safe false",
      "status",
      "next",
      "answer",
    ]);
    passed.length = 0;
    await wire.answered("1");
    expect(passed).toStrictEqual(["status"]);
    passed.length = 0;
    await wire.effect({ effect: "2", kind: "publish", view: offered });
    expect(passed).toStrictEqual([
      "publish, safe false",
      "answer",
      "status",
      "next",
    ]);
  });

  it("keeps a published view over an older answer of what Go shows", async () => {
    const wire = pipe();
    await wire.ready(choices);
    wire.silent = true;
    void wire.driver.check(true);
    (await wire.take("check")).reply(ok());
    await settle();
    const asked = wire.log.filter((item) => item.method === "status").at(-1)!;
    await wire.publish("1", offered);
    asked.reply(ok(atRest(choices)));
    await settle();
    expect(wire.driver.snapshot()).toMatchObject(offered);
  });

  it("takes no rest seen before a move for the present one", async () => {
    const wire = pipe();
    await wire.ready(choices);
    wire.silent = true;
    void wire.driver.check(true);
    (await wire.take("check")).reply(ok());
    await settle();
    const asked = wire.log.filter((item) => item.method === "status").at(-1)!;
    // Another command came and went while that question was out.
    void wire.driver.check(true);
    (await wire.take("check")).reply(ok());
    await settle();
    asked.reply(ok(atRest(choices)));
    await settle();
    expect(wire.driver.ownerHandoffSafe()).toBe(false);
    expect(wire.sent("status").at(-1)).not.toBe(asked);
    wire
      .sent("status")
      .at(-1)!
      .reply(ok(atRest(choices)));
    await settle();
    expect(wire.driver.ownerHandoffSafe()).toBe(true);
  });

  it("ends where Go says that its updater is lost", async () => {
    const wire = pipe();
    await wire.ready(choices);
    wire.state = atRest({ ...choices, lost: true });
    void wire.driver.check(true).catch(() => undefined);
    (await wire.take("check")).reply(ok());
    await settle();
    expect(wire.driver.snapshot()).toMatchObject(restart);
  });

  it("ends a pending command once Go is twice seen at rest, half a second apart", async () => {
    const wire = pipe();
    await wire.ready(choices);
    let ended = false;
    void wire.driver.check(true).then(() => {
      ended = true;
    });
    const before = wire.sent("status").length;
    (await wire.take("check")).reply(commandPending);
    await settle();
    expect(wire.sent("status")).toHaveLength(before + 1);
    await vi.advanceTimersByTimeAsync(499);
    await settle();
    expect(ended).toBe(false);
    expect(wire.sent("status")).toHaveLength(before + 1);
    await vi.advanceTimersByTimeAsync(1);
    await settle();
    expect(ended).toBe(true);
    // The second rest, and what Go shows after the command.
    expect(wire.sent("status")).toHaveLength(before + 3);
  });

  it("waits longer after each refusal for backpressure, and gives a command up after five", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const running = wire.driver.check(true);
    for (const wait of [50, 100, 150, 200]) {
      const sent = wire.sent("check").length;
      (await wire.take("check")).reply(refusedForBackpressure);
      await settle();
      await vi.advanceTimersByTimeAsync(wait - 1);
      expect(wire.sent("check")).toHaveLength(sent);
      await vi.advanceTimersByTimeAsync(1);
      expect(wire.sent("check")).toHaveLength(sent + 1);
    }
    (await wire.take("check")).reply(refusedForBackpressure);
    await running;
    expect(wire.sent("check")).toHaveLength(5);
    // One request asked five times, not five commands.
    const ids = wire.sent("check").map((item) => item.operationId);
    expect(ids[0]).toEqual(expect.any(String));
    expect(new Set(ids).size).toBe(1);
  });

  it("does not send a command the wire cannot carry", async () => {
    const wire = pipe();
    await wire.ready(choices);
    await wire.driver.restartConfirmed("");
    expect(wire.sent("confirm")).toHaveLength(0);
  });

  it("sends the confirmed version, and restarts for the one Go names", async () => {
    const wire = await holding({
      restart: vi.fn(async () => ({ status: "accepted" })),
    });
    void wire.driver.restartConfirmed("2.0.0");
    expect((await wire.take("confirm")).body.version).toBe("2.0.0");
    await wire.effect({
      effect: "3",
      kind: "restart",
      package: named,
      confirmedVersion: "2.0.0",
    });
    expect(wire.ports.restart!.mock.calls).toStrictEqual([
      [ready, { kind: "interrupt-browser", version: "2.0.0" }],
    ]);
  });

  it("rejects a command whose outcome Go does not know, and sends it once", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const rejected = expect(wire.driver.check(true)).rejects.toMatchObject({
      state: "unknown",
      code: "update_outcome_unknown",
    });
    (await wire.take("check")).reply(
      outcome({ status: "unknown", code: "update_outcome_unknown" }),
    );
    await rejected;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(wire.sent("check")).toHaveLength(1);
  });

  // Refused, nothing was written; any other end leaves the choice unknown.
  it.each([
    [notOpen, "refused", "UNAVAILABLE"],
    [closedThere, "refused", "UNAVAILABLE"],
    [
      outcome({ status: "unavailable", code: "update_busy" }),
      "unknown",
      "OUTCOME_UNKNOWN",
    ],
    [
      outcome({ status: "unknown", code: "update_outcome_unknown" }),
      "unknown",
      "OUTCOME_UNKNOWN",
    ],
    [ok({ status: "other" }), "unknown", "OUTCOME_UNKNOWN"],
  ])("says what became of a choice from Go's reply, %#", async (...row) => {
    const [reply, status, code] = row;
    const wire = pipe();
    await wire.ready(choices);
    const automatic = wire.driver.setAutomaticUpdatePreference(true);
    (await wire.take("automatic")).reply(reply);
    expect(await automatic).toStrictEqual({
      status,
      code: `UPDATE_AUTOMATIC_PREFERENCE_${code}`,
    });
    const onQuit = wire.driver.setInstallOnQuitPreference(true);
    (await wire.take("onquit")).reply(reply);
    expect(await onQuit).toStrictEqual({
      status,
      code: `UPDATE_QUIT_PREFERENCE_${code}`,
    });
  });

  it("reads an initialization that outlives its request from what Go shows", async () => {
    const wire = pipe();
    wire.state = atRest({ ...choices, initializing: true });
    let initialized = false;
    void wire.driver.initialize().then(() => {
      initialized = true;
    });
    (await wire.take("open")).reply(commandPending);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(initialized).toBe(false);
    await wire.driver.check(true);
    expect(wire.sent("check")).toHaveLength(0);
    wire.state = atRest({ ...choices, view: offered });
    await vi.advanceTimersByTimeAsync(1_000);
    expect(initialized).toBe(true);
    expect(wire.driver.snapshot()).toMatchObject(offered);
    expect(wire.sent("open")).toHaveLength(1);
  });

  it("asks five times for effects of an updater that is not open yet", async () => {
    const wire = pipe();
    void wire.driver.initialize();
    for (let refusal = 1; refusal < 5; refusal++) {
      (await wire.take("next")).reply(notOpen);
      await settle();
      expect(wire.sent("next")).toHaveLength(refusal);
      await vi.advanceTimersByTimeAsync(50);
    }
    expect(wire.driver.snapshot()).toMatchObject({ phase: "idle" });
    (await wire.take("next")).reply(notOpen);
    await settle();
    expect(wire.driver.snapshot()).toMatchObject(restart);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(wire.sent("next")).toHaveLength(5);
  });

  it("stops the progress of a download Go refuses to hear of, not the download", async () => {
    let report!: (value: unknown) => void;
    let finish!: (value: unknown) => void;
    const wire = pipe({
      download: vi.fn((_build: string, progress: typeof report) => {
        report = progress;
        return new Promise((resolve) => (finish = resolve));
      }),
    });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "download", buildId: hex("a") });
    report({ stage: "transferring", receivedBytes: 1, totalBytes: 10 });
    report({ stage: "transferring", receivedBytes: 2, totalBytes: 10 });
    (await wire.take("progress")).reply(
      outcome({ status: "refused", code: "update_effect_not_outstanding" }),
    );
    await settle();
    expect(wire.sent("progress")).toHaveLength(1);
    finish({ ok: true, update: ready });
    expect(await wire.answered("1")).toStrictEqual({
      result: "staged",
      package: named,
    });
  });

  it("gives a close five refusals, 50 ms apart, and confirms none", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const rejected = expect(wire.driver.close()).rejects.toThrow(
      "UPDATE_NOTICE_OUTCOME_UNKNOWN",
    );
    for (let refusal = 1; refusal < 5; refusal++) {
      (await wire.take("close")).reply(notOpen);
      await settle();
      await vi.advanceTimersByTimeAsync(49);
      expect(wire.sent("close")).toHaveLength(refusal);
      await vi.advanceTimersByTimeAsync(1);
    }
    (await wire.take("close")).reply(notOpen);
    await rejected;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(wire.sent("close")).toHaveLength(5);
  });

  it("takes the end of Go's effects after a close for no loss", async () => {
    const wire = pipe();
    await wire.ready({ ...choices, view: offered });
    const next = await wire.take("next");
    const closing = wire.driver.close();
    next.reply(closedThere);
    (await wire.take("close")).reply(ok());
    await closing;
    expect(wire.driver.snapshot()).toMatchObject(offered);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  // Go starts nothing more, and may not apply; nobody waits for its reply.
  it.each([
    ["before the first state", false, 3_000, "UPDATE_QUIT_OWNER_UNAVAILABLE"],
    ["past its deadline", true, 1_000, "UPDATE_QUIT_DEADLINE_EXPIRED"],
  ])("tells Go of a Quit that comes %s", async (_when, open, at, code) => {
    const wire = pipe();
    if (open) await wire.ready(choices);
    else void wire.driver.initialize();
    expect(
      await wire.driver.applyOnNormalQuit({
        kind: "ordinary-quit",
        deadlineAt: at,
      }),
    ).toStrictEqual({ status: "skipped", code });
    expect(wire.sent("quit").map(({ body }) => body)).toMatchObject([
      {
        kind: "ordinary-quit",
        deadlineAt: String(at),
        eligibility: "unconfirmed",
      },
    ]);
  });

  // A first ask that Go refused ran nothing; one it held may have.
  it("calls a refused Quit skipped only where Go never held it", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const receipt = wire.driver.applyOnNormalQuit(quit);
    expect(wire.driver.applyOnNormalQuit(quit)).toBe(receipt);
    (await wire.take("quit")).reply(notOpen);
    await expect(receipt).resolves.toStrictEqual({
      status: "skipped",
      code: "UPDATE_QUIT_OWNER_UNAVAILABLE",
    });
    expect(wire.sent("quit")).toHaveLength(1);

    const held = pipe();
    await held.ready(choices);
    const later = held.driver.applyOnNormalQuit(quit);
    (await held.take("quit")).reply(commandPending);
    await settle();
    await vi.advanceTimersByTimeAsync(49);
    expect(held.sent("quit")).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    (await held.take("quit")).reply(notOpen);
    await expect(later).resolves.toStrictEqual(quitUnknown);
  });

  it("shows what Go shows after a Quit before it gives the receipt", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const receipt = wire.driver.applyOnNormalQuit(quit).then((value) => ({
      value,
      view: wire.driver.snapshot(),
    }));
    wire.state = atRest({ ...choices, view: offered });
    (await wire.take("quit")).reply(
      ok({ status: "skipped", code: "UPDATE_QUIT_NOT_READY" }),
    );
    expect(await receipt).toMatchObject({
      value: { status: "skipped", code: "UPDATE_QUIT_NOT_READY" },
      view: offered,
    });
  });

  it("gives a Quit after a loss the outcome the loss left unknown", async () => {
    const wire = await holding();
    await wire.effect({ effect: "3", kind: "restart", package: named });
    await wire.lose();
    const asked = wire.log.length;
    expect(await wire.driver.applyOnNormalQuit(quit)).toStrictEqual({
      status: "unknown",
      code: "UPDATE_HANDOFF_UNKNOWN",
    });
    const rested = pipe();
    await rested.ready(choices);
    await rested.lose();
    expect(await rested.driver.applyOnNormalQuit(quit)).toStrictEqual({
      status: "skipped",
      code: "UPDATE_QUIT_OWNER_UNAVAILABLE",
    });
    expect(wire.log).toHaveLength(asked);
  });
});

// --- the codes ---

const root = new URL("../../../", import.meta.url);
const source = (path: string) => readFileSync(new URL(path, root), "utf8");

// Where the updater's ports are made.
const portFiles = [
  ...readdirSync(new URL("apps/desktop/update/", root))
    .filter((name) => name.endsWith(".ts") && !name.endsWith(".test.ts"))
    .map((name) => `apps/desktop/update/${name}`),
  "apps/desktop/host/admission.ts",
  "apps/desktop/chat/admission.ts",
  "apps/desktop/update/drain.ts",
  "src/modules/release/app/github-release.ts",
];

const excluded: Readonly<Record<string, string>> = {
  TASK_RUNNING: "why obligations.ts calls a task open; no port returns it",
  UPDATE_ADOPTION_DISK_FULL:
    "adoption reads a manifest and writes no download; no port returns it",
  UPDATE_ADOPTION_STAGE_UNAVAILABLE:
    "adoption stages no archive; no port returns it",
  UPDATE_ADOPTION_DOWNLOAD_TIMED_OUT:
    "adoption downloads no archive; no port returns it",
  UPDATE_INITIALIZATION_FAILED: "host.ts shows it where no updater exists",
  UPDATE_NOT_INSTALLED: "host.ts shows it where no updater exists",
};

// A word that is only thrown, or compared with a thrown message, is not given:
// the port that throws it answers lost.
const thrown = /(?:new Error\(|\.message\s*[!=]==)\s*$/u;

describe("release update codes", () => {
  const shared = fixture<Codes>("release-update-codes.json");
  const recheckable = source(
    "apps/engine/modules/release/domain/update/refusal.go",
  )
    .split("var recheckable = []string{")[1]!
    .split("}")[0]!
    .match(/UPDATE_[A-Z_]+/gu)!;

  const given = new Set<string>();
  const templates = new Set<string>();
  for (const path of portFiles) {
    const text = source(path);
    for (const match of text.matchAll(
      /["'`]((?:UPDATE|TASK)_[A-Z0-9_]*)(\$\{)?/gu,
    )) {
      if (match[2]) templates.add(match[1]!);
      else if (
        !match[1]!.endsWith("_") &&
        !thrown.test(text.slice(0, match.index))
      )
        given.add(match[1]!);
    }
  }
  // The two templates expand a closed union of the release domain.
  const union = source("src/modules/release/domain/github.ts")
    .split("export type GithubReleaseErrorCode =")[1]!
    .split(";")[0]!
    .match(/[a-z_]+/gu)!;
  for (const word of union) {
    given.add(`UPDATE_${word.toUpperCase()}`);
    // adoption.ts turns a newer format into the mismatch refusal.
    if (word !== "release_format_newer")
      given.add(`UPDATE_ADOPTION_${word.toUpperCase()}`);
  }

  // The table's lists are the ones of refusal.go: its own test compares them.
  it("takes for passing exactly the blocks Go's timer passes", () => {
    const { codes } = table;
    const passing = [...codes.recheckable, ...codes.confirmedOnly].sort();
    expect(passing.length).toBeGreaterThan(0);
    const every = new Set([
      ...passing,
      ...codes.final,
      ...codes.unresolved,
      ...shared.ports,
      ...shared.desktop,
      ...shared.go,
      ...shared.table,
    ]);
    expect([...every].filter(updateBlockRepeats).sort()).toEqual(passing);
  });

  it("lists every code a port file gives", () => {
    expect([...templates].sort()).toStrictEqual([
      "UPDATE_",
      "UPDATE_ADOPTION_",
    ]);
    const known = new Set([
      ...shared.ports,
      ...shared.table,
      ...recheckable,
      ...Object.keys(excluded),
    ]);
    expect([...given].filter((code) => !known.has(code))).toStrictEqual([]);
  });

  it("lists no code that no port file gives", () => {
    const { ports } = shared;
    expect(ports.filter((code) => !given.has(code))).toStrictEqual([]);
    for (const code of Object.keys(excluded)) {
      expect(given.has(code), code).toBe(true);
      expect(ports).not.toContain(code);
    }
  });

  it("lists the codes the driver says itself", () => {
    const driver = source("apps/desktop/bridge/update.ts");
    for (const code of shared.desktop) expect(driver).toContain(`"${code}"`);
  });
});
