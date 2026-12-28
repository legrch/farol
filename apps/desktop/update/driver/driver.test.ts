import { readdirSync, readFileSync } from "node:fs";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { updateBlockRepeats } from "../../../../src/modules/release/contract/installed";
import type { InstalledUpdaterPorts } from "../../../../src/modules/release/contract/updater";
import {
  atRest,
  choices,
  commandPending,
  failed,
  type Fields,
  lostChannel,
  named,
  offered,
  ok,
  pipe,
  ready,
  readyView,
  replaced,
  restart,
  settle,
  thrown,
} from "../../../../tests/support/update-pipe";
import {
  type Codes,
  differing,
  fixture,
  recorded,
  resolve,
  table,
} from "../../../../tests/support/update-recording";
import { harness } from "../../../../tests/support/update-replay";
import { UpdateDriver } from "./driver.ts";

// --- the codes ---

const root = new URL("../../../../", import.meta.url);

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

describe("the beginning of an update driver, and of its successor", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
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
});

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
    const folder = "apps/desktop/update/driver/";
    const driver = readdirSync(new URL(folder, root))
      .filter((name) => name.endsWith(".ts") && !name.endsWith(".test.ts"))
      .map((name) => source(`${folder}${name}`))
      .join("\n");
    for (const code of shared.desktop) expect(driver).toContain(`"${code}"`);
  });
});
