import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { z } from "zod";
import {
  InstalledUpdater,
  UPDATE_NOTICE_TIMEOUT_MS,
  UPDATE_RECHECK_MS,
  UpdateNoticeTimeoutError,
  type InstalledUpdaterPorts,
} from "../../src/modules/release/app/installed";
import { UPDATE_IDLE_CHECK_MS } from "../../src/modules/release/contract/updater";
import {
  InstalledUpdateViewSchema,
  canRecheckUpdateAdmission,
  updateOutcomeUnresolved,
} from "../../src/modules/release/contract/installed";

// Replays the language-neutral scenario table. The same file is the acceptance
// of the Go controller, so what a row means is stated in its `about` and this
// runner adds no expectation of its own to a row. Ports only: no network, no
// filesystem beyond reading the table, no installed application.

const argumentFields = {
  manual: z.boolean().optional(),
  version: z.string().optional(),
  action: z.enum(["recover", "rollback"]).optional(),
  key: z.string().optional(),
  enabled: z.unknown().optional(),
  scope: z.string().optional(),
  request: z.unknown().optional(),
  expectedBuildId: z.string().optional(),
};
const Command = z.strictObject({ do: z.string(), ...argumentFields });
type Command = z.infer<typeof Command>;
const Interruption = z.strictObject({
  during: Command,
  then: z.unknown().optional(),
});
// A misspelled failure must not pass for a port value.
const Answer = z.unknown().refine((answer) => {
  const thrown = (answer as { throws?: unknown } | null | undefined)?.throws;
  return [undefined, "lost", "notice-timeout"].includes(thrown as string);
}, "unknown failure");
const Step = z
  .strictObject({
    do: z.string().optional(),
    ...argumentFields,
    answer: z.string().optional(),
    with: Answer.optional(),
    progress: z.record(z.string(), z.unknown()).optional(),
    at: z.number().optional(),
    clock: z.literal("unreadable").optional(),
    reply: z.record(z.string(), z.array(Answer)).optional(),
    calls: z.array(z.array(z.unknown()).min(1)),
    view: z.unknown(),
    done: z.array(z.array(z.unknown()).min(1).max(2)).optional(),
    handoffSafe: z.boolean().optional(),
    quit: z.unknown().optional(),
  })
  .refine(
    (step) =>
      [step.do, step.answer, step.progress].filter((act) => act !== undefined)
        .length <= 1,
    "one action per step",
  );
type Step = z.infer<typeof Step>;
const Given = z.strictObject({
  ports: z.array(z.string()),
  steps: z.array(Step),
});
const Table = z.strictObject({
  schema: z.literal("farol.release-updater-cases/1"),
  about: z.array(z.string()),
  constants: z.strictObject({
    idleCheckMs: z.number(),
    recheckMs: z.number(),
    noticeTimeoutMs: z.number(),
  }),
  codes: z.strictObject({
    recheckable: z.array(z.string()),
    confirmedOnly: z.array(z.string()),
    final: z.array(z.string()),
    unresolved: z.array(z.string()),
  }),
  matrix: z.strictObject({
    commands: z.record(
      z.string(),
      z.tuple([z.string(), z.record(z.string(), z.unknown())]),
    ),
    admits: z.record(z.string(), z.array(z.string())),
  }),
  values: z.record(z.string(), z.unknown()),
  givens: z.record(z.string(), Given),
  cases: z.array(
    z.strictObject({
      name: z.string(),
      given: z.string().optional(),
      ports: z.array(z.string()).optional(),
      steps: z.array(Step).min(1),
    }),
  ),
});

const table = Table.parse(
  JSON.parse(
    readFileSync(
      new URL("../fixtures/release-updater-cases.json", import.meta.url),
      "utf8",
    ),
  ),
);

/** Replace every `$name` with its value. A misspelled name fails the case. */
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

/** Only Go says what its timer installs: the class serves a controller that has
 * no timer. */
function withoutTimer(view: unknown) {
  const { installsByItself: _, ...shown } = view as Record<string, unknown>;
  return shown;
}

const requiredPorts = [
  "recover",
  "discover",
  "download",
  "skip",
  "defer",
  "retain",
  "restart",
  "restore",
];
const optionalPorts = [
  "readAutomaticUpdatePreference",
  "writeAutomaticUpdatePreference",
  "readInstallOnQuitPreference",
  "writeInstallOnQuitPreference",
  "notice",
  "noticeSeen",
  "noticeFailureResolved",
  "prepareLocal",
  "applyOnQuit",
  "canInstallOnNormalQuit",
];

type Held = Readonly<{
  resolve(value: unknown): void;
  reject(error: Error): void;
}>;

function failure(answer: unknown): Error | null {
  const thrown = (answer as { throws?: unknown } | null)?.throws;
  if (thrown === "notice-timeout") return new UpdateNoticeTimeoutError();
  return thrown === "lost" ? new Error("answer lost") : null;
}

function harness(present: readonly string[]) {
  let now = 1_000;
  let clockUnreadable = false;
  let calls: unknown[][] = [];
  let done: unknown[][] = [];
  let replies: Record<string, unknown[]> = {};
  const held = new Map<string, Held[]>();
  let progress: ((value: never) => void) | undefined;
  let updater: InstalledUpdater;

  const record = (port: string, args: unknown[]) => {
    const kept = [...args];
    while (kept.length > 0 && kept.at(-1) === undefined) kept.pop();
    calls.push([port, ...json(kept)]);
  };
  /** The next scripted answer, after any command it issues during the call. */
  const scripted = (port: string) => {
    if (!replies[port]?.length) return null;
    const answer = replies[port].shift();
    if (answer === null || typeof answer !== "object" || !("during" in answer))
      return { answer };
    const interruption = Interruption.parse(answer);
    expect("then" in interruption, `${port}: then`).toBe(port !== "publish");
    issue(interruption.during);
    return { answer: interruption.then };
  };
  // A retained write succeeds without a value.
  const settled = (port: string, answer: unknown) =>
    port === "retain" && answer === null ? undefined : answer;

  const asynchronous =
    (port: string) =>
    (...args: unknown[]) => {
      if (port === "download") {
        progress = args[0] as (value: never) => void;
        record(port, []);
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

  const commands: Record<string, (command: Command) => Promise<unknown>> = {
    initialize: () => updater.initialize(),
    check: (step) => updater.check(step.manual),
    manualCheck: () => updater.manualCheck(),
    scheduledCheck: () => updater.scheduledCheck(),
    download: () => updater.download(),
    skip: () => updater.skip(),
    later: () => updater.later(),
    restart: () => updater.restart(),
    restartConfirmed: (step) => updater.restartConfirmed(step.version!),
    restore: (step) => updater.restore(step.action!),
    prepareLocal: (step) => updater.prepareLocal(step.expectedBuildId),
    close: () => updater.close(),
    applyOnNormalQuit: (step) =>
      updater.applyOnNormalQuit(json(step.request) as never),
    acknowledgeNotice: (step) => updater.acknowledgeNotice(step.key!),
    setAutomaticUpdatePreference: (step) =>
      updater.setAutomaticUpdatePreference(
        step.enabled as boolean,
        step.scope as "download-and-install" | undefined,
      ),
    setInstallOnQuitPreference: (step) =>
      updater.setInstallOnQuitPreference(step.enabled as boolean),
  };
  const issue = (request: Command) => {
    const name = request.do;
    const command = commands[name];
    if (!command) throw new Error(`no command ${name}`);
    void command(request).then(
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
      if (clockUnreadable) throw new Error("clock unreadable");
      return now;
    },
    cancelPending: () => record("cancelPending", []),
    publish: (view: unknown) => {
      record("publish", [view]);
      const error = failure(scripted("publish")?.answer);
      if (error) throw error;
    },
  };
  for (const port of requiredPorts) ports[port] = asynchronous(port);
  for (const port of present) {
    if (!optionalPorts.includes(port)) throw new Error(`no port ${port}`);
    ports[port] = asynchronous(port);
  }
  if (present.includes("canInstallOnNormalQuit"))
    ports.canInstallOnNormalQuit = () => {
      record("canInstallOnNormalQuit", []);
      const reply = scripted("canInstallOnNormalQuit");
      if (!reply) return true;
      const error = failure(reply.answer);
      if (error) throw error;
      return reply.answer;
    };
  updater = new InstalledUpdater(ports as InstalledUpdaterPorts);

  return async (raw: Step, label: string) => {
    const step = resolve(raw) as Step;
    calls = [];
    done = [];
    replies = structuredClone(step.reply ?? {});
    if (step.at !== undefined) now = step.at;
    clockUnreadable = step.clock === "unreadable";

    if (step.do !== undefined) issue({ ...step, do: step.do });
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
    // Every port is in memory, so one macrotask drains all that can proceed.
    await new Promise<void>((next) => setImmediate(next));

    const view = json(updater.snapshot());
    const published = step.calls.map((call) =>
      call[0] === "publish" ? ["publish", withoutTimer(call[1])] : call,
    );
    expect(calls, `${label}: calls`).toStrictEqual(published);
    expect(view, `${label}: view`).toStrictEqual(withoutTimer(step.view));
    expect(
      InstalledUpdateViewSchema.safeParse(view).success,
      `${label}: view is a public view`,
    ).toBe(true);
    const sorted = (list: unknown[]) =>
      list.map((entry) => JSON.stringify(entry)).sort();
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
  };
}

describe("release updater scenario table", () => {
  it.each(table.cases)("$name", async (row) => {
    const given = row.given === undefined ? null : table.givens[row.given];
    expect(given, `given ${row.given}`).toBeDefined();
    expect(given === null || row.ports === undefined).toBe(true);
    const run = harness(given?.ports ?? row.ports ?? []);
    for (const [index, step] of (given?.steps ?? []).entries())
      await run(step, `given ${row.given} step ${index}`);
    for (const [index, step] of row.steps.entries())
      await run(step, `step ${index}`);
  });
});

describe("release updater scenario table coverage", () => {
  const rows = table.cases.map((row) => ({
    ...row,
    all: [
      ...(row.given === undefined ? [] : table.givens[row.given]!.steps),
      ...row.steps,
    ],
  }));

  it("names each case once and uses every given and value", () => {
    expect(new Set(rows.map((row) => row.name)).size).toBe(rows.length);
    expect(
      Object.keys(table.givens).filter(
        (name) => !rows.some((row) => row.given === name),
      ),
    ).toStrictEqual([]);
    const body = JSON.stringify([table.values, table.givens, table.cases]);
    expect(
      Object.keys(table.values).filter(
        (name) => !body.includes(JSON.stringify(`$${name}`)),
      ),
    ).toStrictEqual([]);
  });

  it("states the constants and code lists the release module holds", () => {
    expect(table.constants).toStrictEqual({
      idleCheckMs: UPDATE_IDLE_CHECK_MS,
      recheckMs: UPDATE_RECHECK_MS,
      noticeTimeoutMs: UPDATE_NOTICE_TIMEOUT_MS,
    });
    expect(table.codes.recheckable).toHaveLength(7);
    for (const code of table.codes.recheckable)
      expect(canRecheckUpdateAdmission(code), code).toBe(true);
    for (const code of [...table.codes.confirmedOnly, ...table.codes.final])
      expect(canRecheckUpdateAdmission(code), code).toBe(false);
    for (const code of table.codes.unresolved)
      expect(updateOutcomeUnresolved(code), code).toBe(true);
  });

  // The matrix is complete only if a state's refused commands are replayed and
  // every command it admits has a row that starts in that state and acts.
  it("refuses every command a state does not admit", () => {
    const { commands, admits } = table.matrix;
    for (const [state, admitted] of Object.entries(admits)) {
      const refusal = rows.find(
        (row) =>
          row.name === `refused: every command that ${state} does not admit`,
      );
      expect(refusal?.given, state).toBe(state);
      const refused = Object.entries(commands)
        .filter(([key]) => !admitted.includes(key))
        .map(([, [name, args]]) => ({ do: name, ...args }));
      expect(
        refusal!.steps.map(({ calls, view: _view, done: _done, ...action }) => {
          expect(calls, state).toStrictEqual([]);
          return action;
        }),
        state,
      ).toStrictEqual(refused);
    }
    expect(Object.keys(admits).sort()).toStrictEqual(
      Object.keys(table.givens)
        .filter((name) => !/^(auto|notice|quit.)/u.test(name))
        .sort(),
    );
  });

  it("exercises every command a state admits, and close and Quit everywhere", () => {
    const { commands, admits } = table.matrix;
    const missing: string[] = [];
    for (const [state, admitted] of Object.entries(admits)) {
      const acting = rows.filter((row) => row.given === state);
      for (const key of admitted) {
        const [name, args] = commands[key]!;
        const exercised = acting.some((row) =>
          row.steps.some(
            (step) =>
              step.do === name &&
              step.calls.length > 0 &&
              Object.entries(args).every(
                ([field, value]) => step[field as keyof Step] === value,
              ),
          ),
        );
        if (!exercised) missing.push(`${state}: ${key}`);
      }
      for (const name of ["close", "applyOnNormalQuit"])
        if (!acting.some((row) => row.steps.some((step) => step.do === name)))
          missing.push(`${state}: ${name}`);
    }
    expect(missing).toStrictEqual([]);
  });

  it("holds a golden view for every public phase the updater can show", () => {
    const phases = new Set(
      rows.flatMap((row) =>
        row.all.map((step) => (resolve(step.view) as { phase: string }).phase),
      ),
    );
    // `unavailable` belongs to the host, which has no updater to ask.
    expect([...phases].sort()).toStrictEqual(
      InstalledUpdateViewSchema.options
        .map((option) => option.shape.phase.value)
        .filter((phase) => phase !== "unavailable")
        .sort(),
    );
  });
});
