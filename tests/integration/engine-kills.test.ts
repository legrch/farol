// The engine is killed at every step of each live flow, and the desktop does
// what it does then. The steps are not listed: a first run of the flow shows the
// requests it makes, and each one that has an effect gives its places to kill
// at. After every kill the same few things have to hold. What the desktop has
// and has not here is said in tests/support/desk.ts.
import { createHash, randomUUID } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { afterAll, beforeAll, expect, it, vi } from "vitest";

import { ConnectorMutationBridge } from "../../apps/desktop/mcp/engine/change";
import { ConnectorProcessBridge } from "../../apps/desktop/mcp/engine/process";
import { UpdateDriver } from "../../apps/desktop/update/driver/driver";
import { mappedOperationOutcome } from "../../apps/desktop/ipc/operations/outcomes";
import type { InstalledUpdaterPorts } from "../../src/modules/release/contract/updater";
import {
  build,
  buildDeskEngine,
  launch,
  machine,
  tunnelId,
  waitFor,
  type Desk,
  type DeskEngine,
  type Machine,
} from "../support/desk";
import type { Point } from "../support/engine-link";
import { confirmedGuide, folderGuide } from "../e2e/lib/folder-guide";

vi.mock(
  "electron",
  async () => (await import("../support/desk-electron")).electron,
);
vi.mock("original-fs", async () => ({
  promises: (await import("node:fs")).promises,
}));
vi.mock("node:child_process", async (original) => {
  const real = await original<typeof import("node:child_process")>();
  const { running } = await import("../support/desk-electron");
  return {
    ...real,
    spawn: (...given: Parameters<typeof real.spawn>) => {
      const child = real.spawn(...given);
      if (given[1]?.[0] === "serve")
        running.getStore()!.link.attach(child as never);
      return child;
    },
  };
});
// The engine makes every connector's root in the machine's own directory for it.
vi.mock("../../apps/desktop/mcp/engine/parent", async (original) =>
  process.platform === "linux" ? { connectorParent: "/tmp" } : await original(),
);
// The lease is a lock of macOS, and an update has nothing to install.
vi.mock("../../apps/desktop/update/host", async (original) => ({
  ...(await original<object>()),
  withInstalledStartupFence: (...given: unknown[]) =>
    (given[4] as (...args: unknown[]) => unknown)(null, async () => true, {}),
}));
vi.mock("../../apps/desktop/update/lease", async (original) => ({
  ...(await original<object>()),
  isPromotionLeaseHeldSync: () => false,
  acquirePromotionLease: async () => ({}),
  verifyPromotionLease: async () => true,
  releasePromotionLease: async () => undefined,
}));
vi.mock("../../apps/desktop/update/runtime", async (original) => ({
  ...(await original<object>()),
  createInstalledUpdateRuntime: (await import("../support/desk-electron"))
    .idleUpdater,
}));

let root = "";
let engine: DeskEngine;
beforeAll(() => {
  // What the desktop writes of each lost engine is not what is asked here.
  for (const kind of ["error", "warn"] as const)
    vi.spyOn(console, kind).mockImplementation(() => undefined);
  const parent = path.resolve("_output/tmp");
  fs.mkdirSync(parent, { recursive: true, mode: 0o700 });
  root = fs.realpathSync(fs.mkdtempSync(path.join(parent, "kills-")));
  const directory = path.join(root, "engine");
  fs.mkdirSync(directory, { mode: 0o700 });
  engine = buildDeskEngine(directory);
}, 300_000);
afterAll(() => {
  fs.rmSync(root, { recursive: true, force: true, maxRetries: 5 });
});

type Reply = Readonly<{ ok: boolean; error?: string }>;
type Place = Point | Readonly<{ how: "client"; command: string }>;

type Flow = Readonly<{
  /** Requests it is killed at, whatever others there are. */
  through: readonly string[];
  /** Whether the connector runs before it. */
  connected: boolean;
  prepare?: (mac: Machine, desk: Desk) => Promise<void>;
  act: (mac: Machine, desk: Desk) => Promise<Reply>;
  /** Whether it did what it is for, asked before and after it. */
  did?: (mac: Machine, desk: Desk) => boolean;
  /** The owner wants no connector after it: always, or where it was not refused. */
  stops?: "always" | "unrefused";
  /** Commands of the client in which it kills too. */
  client?: readonly string[];
  /** What the owner does again where it was not done. */
  again?: (mac: Machine, desk: Desk) => Promise<Reply>;
  /** Each time is one more message: he does it again also where it was done. */
  sends?: true;
  /** The app goes with it. */
  quits?: true;
  /** Whether Farol gives the connection back by itself after it. */
  resumes?: (mac: Machine) => boolean;
  /** It takes access away: not saved and not answered, nothing is served. */
  takes?: true;
}>;

const FACTS = "computer.desktop.facts";
const key = "fixture-runtime-key-0000000000000000";
const before = "one\ntwo\n";
const after = "one\none\ntwo\n";
const note = (mac: Machine) =>
  fs.readFileSync(path.join(mac.at("one"), "note.md"), "utf8");
const folders = (desk: Desk) =>
  desk.settings().computer.workspaces.map((folder) => folder.root);
const folder = (desk: Desk, at = 0) =>
  desk.settings().computer.workspaces[at]!.workspaceId;
const passed = (reply: Reply): void => {
  if (!reply.ok) throw new Error(`the setup: ${reply.error}`);
};
const refusal = (reply: Reply) => (reply.ok ? undefined : reply.error);
const told = (status: string): Reply =>
  status === "ok" ? { ok: true } : { ok: false, error: status };

const add = (mac: Machine, desk: Desk) => {
  mac.picks = mac.at("two");
  return desk.ask({ kind: "computer.add-workspace", access: "read" });
};
const remove = (_: Machine, desk: Desk) =>
  desk.ask({ kind: "computer.remove-workspace", workspaceId: folder(desk) });
async function edit(desk: Desk, line = "one"): Promise<Reply> {
  const found = await desk.ask({
    kind: "computer.prepare-workspace-edit",
    workspaceId: folder(desk),
  });
  if (!found.ok || found.evidence?.kind !== "computer.workspace-edit-preview")
    return found;
  return desk.ask({
    kind: "computer.apply-workspace-edit",
    operationId: found.evidence.operationId,
    oldText: `${line}\n`,
    newText: `${line}\n${line}\n`,
  });
}
const ping = (_: Machine, desk: Desk) =>
  desk.ask({
    kind: "connector.test-connection",
    operationId: randomUUID(),
    taskId: "",
  });
/** An update is let in, which ends the connector, and is then called off. */
async function update(_: Machine, desk: Desk): Promise<Reply> {
  const admitted = await desk.within(() =>
    desk.updates.options!.acquireAdmission(async () => true),
  );
  if (!admitted.ok) return { ok: false, error: admitted.code };
  await desk.within(() => admitted.release());
  return { ok: true };
}
/** The owner enters the key and connects. */
const saves = (desk: Desk) => {
  const recovery = desk.recovery();
  return desk.ask({
    kind: "connector.save-and-connect",
    operationId: randomUUID(),
    buildId: build.buildId,
    tunnelId: recovery?.tunnelId ?? tunnelId,
    runtimeKey: key,
    ...(recovery ? { recovery } : {}),
  });
};
/** What the window's button sends. */
async function connects(_: Machine, desk: Desk): Promise<Reply> {
  const held = desk.connector();
  if (desk.core().connection.seen?.running && held.runtime?.state === "ready")
    return { ok: true };
  if (desk.recovery() !== null || held.credential !== "stored")
    return saves(desk);
  const reply: Reply = await desk.ask({
    kind: held.runtime === null ? "connector.start" : "connector.repair",
  });
  // Refused only because Farol is giving the connection back: then it comes.
  if (refusal(reply) !== "CONNECTOR_ALREADY_RUNNING") return reply;
  await waitFor(
    "the connection Farol gives back",
    () => desk.core().connection.seen?.running === true,
  );
  return { ok: true };
}

const flows: Record<string, Flow> = {
  start: {
    through: ["computer.connector.start"],
    connected: false,
    client: ["init", "doctor", "run"],
    act: (_, desk) => desk.ask({ kind: "connector.start" }),
    did: (mac) => mac.clients().length === 1,
  },
  Stop: {
    through: ["computer.connector.stop"],
    connected: true,
    stops: "always",
    act: (_, desk) => desk.ask({ kind: "connector.stop" }),
    did: (mac) => mac.clients().length === 0,
  },
  "folder add": {
    through: ["computer.authority.change"],
    connected: true,
    act: add,
    did: (mac, desk) => folders(desk).includes(mac.at("two")),
    again: add,
  },
  "folder remove": {
    through: ["computer.authority.change"],
    connected: true,
    stops: "unrefused",
    takes: true,
    act: remove,
    did: (mac, desk) => !folders(desk).includes(mac.at("one")),
    again: remove,
  },
  "key change": {
    through: ["computer.connector.connect"],
    connected: false,
    act: (_, desk) =>
      desk.ask({
        kind: "connector.save-and-connect",
        operationId: randomUUID(),
        buildId: build.buildId,
        tunnelId: `tunnel_${"b".repeat(32)}`,
        runtimeKey: key.replaceAll("0", "1"),
      }),
    did: (_, desk) =>
      desk.connector().tunnelId !== tunnelId &&
      !desk.settings().setup.connect.outcomeUnknown,
  },
  edit: {
    through: [
      "computer.folder.prepare",
      "computer.folder.preview",
      "computer.folder.apply",
    ],
    connected: true,
    // An edit ends the check of its folder, and only a checked one is given back.
    resumes: (mac) => note(mac) === before,
    act: (_, desk) => edit(desk),
    did: (mac) => note(mac) === after,
    again: (_, desk) => edit(desk),
  },
  search: {
    through: ["computer.folder.search"],
    connected: true,
    resumes: () => true,
    act: (_, desk) => search(desk),
    again: (_, desk) => search(desk),
  },
  Ping: {
    through: [
      "computer.check.claim",
      "computer.check.prepare",
      "computer.check.advance",
    ],
    connected: true,
    resumes: () => true,
    prepare: async (_, desk) => {
      const { tunnelId, generation } = desk.connector();
      passed(
        await desk.ask({
          kind: "connector.select-chatgpt-app",
          name: "Farol Computer",
          tunnelId,
          connectorGeneration: generation,
        }),
      );
    },
    act: ping,
    did: (mac) => mac.sends > 0,
    again: ping,
    sends: true,
  },
  "update preparation": {
    through: [
      "computer.authority.hold",
      "computer.launch.drain",
      "computer.launch.release",
      "computer.authority.release",
    ],
    connected: true,
    resumes: () => true,
    act: update,
    again: update,
  },
  Quit: {
    through: ["computer.connector.stop", "core.fresh.close"],
    connected: true,
    quits: true,
    act: async (_, desk) => told((await desk.quit()) ? "ok" : "unknown"),
    did: (mac) => mac.clients().length === 0,
  },
};
const search = (desk: Desk) =>
  desk.ask({
    kind: "computer.search-workspace",
    workspaceId: folder(desk),
    relativePath: ".",
    pattern: "two",
  });

/** A desktop whose owner has a folder and a connector, as the flow finds it. */
async function ready(flow: Pick<Flow, "connected" | "prepare">) {
  const mac = machine(engine, root);
  fs.writeFileSync(path.join(mac.at("one"), "note.md"), before);
  const desk = await launch(mac);
  try {
    passed(await desk.ask({ kind: "computer.add-workspace", access: "write" }));
    const guide = folderGuide(desk.settings(), build.buildId, folder(desk));
    confirmedGuide(guide, await desk.ask(guide));
    passed(await desk.ask({ kind: "connector.discover-client" }));
    passed(await connects(mac, desk));
    await flow.prepare?.(mac, desk);
    if (!flow.connected) passed(await desk.ask({ kind: "connector.stop" }));
    // The window has its answer before the engine is told that the command ended.
    // Told later, that would be a request of the flow, in one run of it and not in
    // the next.
    expect(await desk.rests(), "the facts of the setup").toBe(true);
  } catch (error) {
    await desk.crash().catch(() => undefined);
    mac.remove();
    throw error;
  }
  return { mac, desk };
}

/** What the window shows of the connector is what there is of it. */
async function shown(mac: Machine, desk: Desk): Promise<void> {
  const view = () => ({
    clients: mac.clients().length,
    seen: desk.core().connection.seen?.running === true,
    saved: desk.connector().runtime?.state ?? null,
  });
  // A saved connection that does not run is shown as one that is saved.
  const right = () => {
    const { clients, seen, saved } = view();
    return (
      clients <= 1 &&
      seen === (clients === 1) &&
      saved !== "outcome_unknown" &&
      (saved === "ready" || !seen)
    );
  };
  await waitFor("the window to be right", right).catch(() => {
    throw new Error(`the window shows ${JSON.stringify(view())}`);
  });
}

const NOT_SAVED = "SETTINGS_CHANGE_NOT_SAVED";
/** What the window says of the access while it is held. */
function held(desk: Desk): string | undefined {
  const shown = desk.cells.desk.configuration.get()!.snapshot();
  return shown.status === "ready" ? shown.accessHeld : undefined;
}

/** The connection that Farol gives back by itself is there, and runs once. */
const back = (mac: Machine, desk: Desk): Promise<void> =>
  waitFor(
    "the connection Farol gives back",
    () =>
      mac.clients().length === 1 &&
      desk.core().connection.seen?.running === true,
  );

/**
 * An edit without its result: the window offers to read it, then to go on.
 * Answers whether the result stays unknown.
 */
async function settled(mac: Machine, desk: Desk): Promise<boolean> {
  let unknown = false;
  const left = desk.settings().computer.pendingEdit;
  if (left) {
    const { operationId } = left;
    const found = await desk.ask({
      kind: "computer.observe-workspace-edit",
      operationId,
    });
    unknown = !found.ok && mappedOperationOutcome(found.error) === "unknown";
    if (!unknown)
      expect(note(mac), `the edit's result ${refusal(found)}`).toBe(
        found.ok ? after : before,
      );
    const kept = await desk.ask({
      kind: "computer.ack-workspace-edit",
      operationId,
    });
    expect(refusal(kept), "the edit's end").toBeUndefined();
  }
  // Farol checks the folder of an unknown edit by itself, and gives back the
  // connection it stopped for that.
  if (unknown)
    await waitFor(
      "the folder's check",
      () =>
        !desk.settings().setup.computer.outcomeUnknown &&
        desk.core().connection.seen?.running === true,
    );
  return unknown;
}

/** Everything that has to hold once the engine was killed at that place. */
async function kill(flow: Flow, place: Place): Promise<void> {
  const { mac, desk } = await ready(flow);
  let last = desk;
  try {
    const { link } = desk;
    const runs = mac.runs();
    link.arm("method" in place ? place : null);
    if (place.how === "client") mac.killAt(place.command, link.pid());
    const reply = await flow.act(mac, desk);
    if (place.how === "client") link.died();
    // What it leaves behind its answer is a part of it.
    if (!link.killed() && !flow.quits) await desk.rests();
    if (!link.killed()) {
      // The time of the first run was longer: it is killed after its answer.
      if (place.how !== "at") throw new Error("the place was not reached");
      link.kill();
    }
    // A clean Quit lets the next launch connect again.
    const quit = flow.quits ? flow.did?.(mac, desk) : undefined;
    if (flow.quits) {
      await desk.crash();
      last = await launch(mac);
    } else {
      await desk.restarted(1);
      expect(desk.cells.run.engine.get(), "the engine").not.toBe("stopped");
    }

    // 1. Nothing whose outcome is not known is sent again.
    const old = link.sent.filter((one) => one.engine === 1 && one.operationId);
    const effects = new Set(
      old
        .filter(({ method }) => method !== FACTS)
        .filter(({ body }) => body !== "{}")
        .slice(-3)
        .map(({ method, body }) => method + body),
    );
    const repeated = link.sent
      .filter((one) => one.engine > 1)
      .filter(
        (one) =>
          effects.has(one.method + one.body) ||
          old.some(({ operationId }) => operationId === one.operationId),
      );
    expect(repeated, "sent again").toEqual([]);
    const { sends } = mac;
    expect(sends, "messages").toBeLessThanOrEqual(1);
    expect([before, after], "the file").toContain(note(mac));

    // 2. The owner's Stop, or a change that needs one, holds.
    await shown(mac, last);
    const said = mappedOperationOutcome(reply.error);
    const stops =
      flow.stops === "always" ||
      (flow.stops === "unrefused" && (reply.ok || said === "unknown"));
    if (stops) {
      expect(mac.clients(), "a client after the Stop").toEqual([]);
      expect(last.connector().runtime, "a saved runtime").toBeNull();
    }
    // What was saved is found in the settings, and nothing is said of it.
    if (!reply.ok && said === "unknown")
      expect(held(last), "a change without an answer").toBe(
        flow.takes && flow.did?.(mac, last) === false ? NOT_SAVED : undefined,
      );
    // One start is one client, and only what ran comes back.
    if (!flow.connected && !flow.stops)
      expect(mac.runs() - runs, "clients").toBeLessThanOrEqual(2);

    // 3. The answer said what happened.
    const did = flow.quits ? quit : flow.did?.(mac, last);
    if (did === false) expect(reply.ok, "done, and it is not").toBe(false);
    if (did === true && !reply.ok && !flow.quits)
      expect(said, `it is done, and the window has ${reply.error}`).toBe(
        "unknown",
      );

    // 4. What was wanted holds over a crash of the app too.
    if (stops) {
      await desk.crash();
      last = await launch(mac);
      await shown(mac, last);
      expect(mac.clients(), "a client after the next launch").toEqual([]);
    }

    // 5. The owner goes on without another start of the app.
    const unknown = await settled(mac, last);
    if (flow.resumes?.(mac)) await back(mac, last);
    if (unknown) {
      // The lost edit is not known: a new one is of another line.
      const had = note(mac);
      const more = await edit(last, "two");
      expect(refusal(more), "an edit after an unknown one").toBeUndefined();
      expect(note(mac), "the file after it").toBe(`${had}two\n`);
    } else if (flow.again && (flow.sends || did !== true)) {
      expect(mac.sends, "messages before his next").toBe(sends);
      expect(
        refusal(await flow.again(mac, last)),
        "the same once more",
      ).toBeUndefined();
      expect(mac.sends, "messages after it").toBe(sends + (flow.sends ? 1 : 0));
    }
    if (
      flow.through.includes("computer.connector.connect") &&
      last.settings().setup.connect.outcomeUnknown &&
      last.recovery() === null
    ) {
      // Not as it should be: a key change is fenced before the key's file is
      // written, and only the engine that did so can end that (`Configure` in
      // app/services/custody). Lost in between, it leaves a connector that no
      // key the owner enters and no next launch connects again.
      expect(refusal(await saves(last)), "the key once more").toBe(
        "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
      );
      expect(mac.clients(), "a client without its key").toEqual([]);
    } else if (folders(last).length > 0) {
      const on = await connects(mac, last);
      expect(refusal(on), "Connect").toBeUndefined();
      await shown(mac, last);
      expect(mac.clients(), "a client after Connect").toHaveLength(1);
    }
    expect(await last.quit(), "a clean Quit").toBe(true);
    expect(mac.clients(), "a client after Quit").toEqual([]);
  } finally {
    await last.crash().catch(() => undefined);
    mac.remove();
  }
}

/** The places of a flow, from one run of it that nothing disturbs. */
async function places(flow: Flow): Promise<Place[]> {
  const { mac, desk } = await ready(flow);
  try {
    const { link } = desk;
    const from = link.sent.length;
    link.arm(null);
    const reply = await flow.act(mac, desk);
    expect(refusal(reply), "the flow itself").toBeUndefined();
    if (!flow.quits)
      expect(await desk.rests(), "the facts of the flow").toBe(true);
    const counts = new Map<string, number>();
    const found: Place[] = [];
    for (const { method, operationId, took } of link.sent.slice(from)) {
      const nth = (counts.get(method) ?? 0) + 1;
      counts.set(method, nth);
      const reads = method === "computer.folder.search";
      if ((operationId === undefined && !reads) || took === undefined) continue;
      found.push({ method, nth, how: "unread" });
      found.push({ method, nth, how: "unanswered" });
      if (method === FACTS) continue;
      found.push({ method, nth, how: "answered" });
      for (const part of took > 8 ? [0.25, 0.5, 0.75] : [])
        found.push({ method, nth, how: "at", ms: Math.round(took * part) });
    }
    for (const command of flow.client ?? [])
      found.push({ how: "client", command });
    return found;
  } finally {
    await desk.crash().catch(() => undefined);
    mac.remove();
  }
}

const named = (place: Place) =>
  place.how === "client"
    ? `client ${place.command}`
    : `${place.method} #${place.nth} ${place.how}${place.how === "at" ? ` ${place.ms} ms` : ""}`;

// So many Macs at once: most of each is spent waiting for its processes.
const macs = 4;

it.each(Object.entries(flows))(
  "%s",
  async (name, flow) => {
    const began = performance.now();
    const all = await places(flow);
    const reached = all.map((place) => "method" in place && place.method);
    // Each flow changes the facts, if only by the command that is under way.
    for (const method of [FACTS, ...flow.through])
      expect(reached).toContain(method);
    const left = [...all];
    const wrong: string[] = [];
    await Promise.all(
      Array.from({ length: macs }, async () => {
        for (let place = left.shift(); place; place = left.shift())
          await kill(flow, place).catch((error: unknown) => {
            wrong.push(
              `${named(place!)}: ${error instanceof Error ? error.message : String(error)}`,
            );
          });
      }),
    );
    console.info(
      `${name}: ${all.length} places in ${Math.round(performance.now() - began)} ms`,
    );
    expect(wrong.sort(), "after a kill at").toEqual([]);
  },
  240_000,
);

/** The owner's Mac with a running connector, and its end. */
async function connectedMac(
  work: (mac: Machine, desk: Desk) => Promise<Desk>,
): Promise<void> {
  const { mac, desk } = await ready({ connected: true });
  let last = desk;
  try {
    last = await work(mac, desk);
    expect(await last.quit(), "a clean Quit").toBe(true);
    expect(mac.clients(), "a client after Quit").toEqual([]);
  } finally {
    await last.crash().catch(() => undefined);
    mac.remove();
  }
}

// The removal of a folder has no answer. The next engine looks whether it was
// saved, and only one that was not is held, until the owner uses what the window
// offers him.
it.each([
  ["saved", "unanswered", null],
  ["not saved, and kept", "unread", "keep"],
  ["not saved, and made again", "unread", "again"],
] as const)(
  "looks for a removal without an answer: %s",
  (_name, how, then) =>
    connectedMac(async (mac, desk) => {
      desk.link.arm({ method: "computer.authority.change", nth: 1, how });
      const reply = await remove(mac, desk);
      expect(mappedOperationOutcome(refusal(reply)), "its answer").toBe(
        "unknown",
      );
      await desk.restarted(1);
      if (then === null) {
        expect(folders(desk)).toEqual([]);
        expect(held(desk), "of a saved one").toBeUndefined();
        return desk;
      }
      expect(folders(desk)).toEqual([mac.at("one")]);
      expect(desk.cells.desk.configuration.get()!.snapshot()).toMatchObject({
        accessHeld: NOT_SAVED,
        accessStays: { allowed: "folder" },
      });
      expect(refusal(await connects(mac, desk)), "Connect").toBe(NOT_SAVED);
      expect(mac.clients(), "a client over it").toEqual([]);
      const ended =
        then === "keep"
          ? await desk.ask({ kind: "computer.keep-settings" })
          : await remove(mac, desk);
      expect(refusal(ended), "his way out").toBeUndefined();
      expect(held(desk), "after it").toBeUndefined();
      if (then === "again") {
        expect(folders(desk)).toEqual([]);
        return desk;
      }
      expect(refusal(await connects(mac, desk)), "Connect").toBeUndefined();
      await back(mac, desk);
      return desk;
    }),
  60_000,
);

// The app goes too, and the next one is told of nothing: the mark beside the
// settings holds the removal, no connector comes by itself, and the owner has the
// same card.
it(
  "holds a removal that was not saved after a relaunch",
  () =>
    connectedMac(async (mac, desk) => {
      desk.link.arm({
        method: "computer.authority.change",
        nth: 1,
        how: "unread",
      });
      await remove(mac, desk);
      await desk.restarted(1);
      expect(held(desk), "before the relaunch").toBe(NOT_SAVED);
      await desk.crash();
      const next = await launch(mac);
      await waitFor("the card", () => held(next) === NOT_SAVED);
      expect(folders(next)).toEqual([mac.at("one")]);
      expect(refusal(await connects(mac, next)), "Connect").toBe(NOT_SAVED);
      expect(mac.clients(), "a client over it").toEqual([]);
      expect(
        refusal(await next.ask({ kind: "computer.keep-settings" })),
        "his way out",
      ).toBeUndefined();
      expect(held(next), "after it").toBeUndefined();
      expect(refusal(await connects(mac, next)), "Connect").toBeUndefined();
      await back(mac, next);
      return next;
    }),
  60_000,
);

it(
  "comes back three times, and then waits for the owner",
  () =>
    connectedMac(async (mac, desk) => {
      for (const time of [1, 2, 3]) {
        desk.link.kill();
        await desk.restarted(time);
        expect(desk.cells.run.engine.get(), `loss ${time}`).not.toBe("stopped");
        await back(mac, desk);
      }
      desk.link.kill();
      await waitFor(
        "the end of the restarts",
        () => desk.cells.run.engine.get() === "stopped",
      );
      await waitFor("the client's end", () => mac.clients().length === 0);
      const engines = desk.link.engines();
      expect((await search(desk)).ok, "a command without an engine").toBe(
        false,
      );
      expect(desk.link.engines(), "an engine nobody asked for").toBe(engines);
      // Try again starts one engine. Of the connector it starts none any more: its
      // own three starts are used up too, which only the owner's ends.
      desk.within(() => desk.cells.run.retryEngine.get()());
      await desk.restarted(4);
      await waitFor(
        "the connection to stay stopped",
        () => desk.core().connection.seen?.keepsStopping === true,
      );
      expect(mac.clients(), "a fourth start of Farol").toEqual([]);
      expect(refusal(await connects(mac, desk)), "Connect").toBeUndefined();
      await back(mac, desk);
      return desk;
    }),
  120_000,
);

it.each(["before the next engine", "as the next engine opens"])(
  "leaves no engine to a Quit %s",
  (moment) =>
    connectedMac(async (mac, desk) => {
      const lost = desk.link.pid();
      desk.link.kill();
      await waitFor(
        "the loss",
        () => desk.cells.run.engine.get() === "restarting",
      );
      if (moment === "as the next engine opens")
        await waitFor("the next engine", () =>
          desk.link.sent.some(({ engine: number }) => number === 2),
        );
      await desk.quit();
      const newest = desk.link.pid();
      for (const pid of [lost, newest])
        expect(() => process.kill(pid, 0), "an engine after Quit").toThrow();
      expect(mac.clients(), "a client after Quit").toEqual([]);
      const next = await launch(mac);
      await shown(mac, next);
      expect(refusal(await connects(mac, next)), "Connect").toBeUndefined();
      await back(mac, next);
      return next;
    }),
  60_000,
);

it(
  "admits no update during a restart, and one after it",
  () =>
    connectedMac(async (mac, desk) => {
      desk.link.kill();
      await waitFor(
        "the loss",
        () => desk.cells.run.engine.get() === "restarting",
      );
      expect(await update(mac, desk)).toEqual({
        ok: false,
        error: "UPDATE_WORK_PENDING",
      });
      await desk.restarted(1);
      await back(mac, desk);
      expect(refusal(await update(mac, desk)), "an update").toBeUndefined();
      await back(mac, desk);
      return desk;
    }),
  60_000,
);

// The ports are scripted, and Go decides on both sides of the kill. Whether the
// records hold a package is all that the next engine learns of the lost one.
it(
  "begins the updater again over the next engine, from the records",
  () =>
    connectedMac(async (mac, desk) => {
      const recover = vi.fn(async () => ({ ok: true, update: null }));
      const discover = vi.fn(async () => ({
        ok: true,
        release: null,
        declinedBuildId: null,
        choices: { skippedVersion: null, deferredVersion: null },
      }));
      const first = new UpdateDriver(desk.core().updates, {
        now: Date.now,
        publish: () => undefined,
        cancelPending: () => undefined,
        recover,
        discover,
      } as unknown as InstalledUpdaterPorts);
      const searched = (driver: UpdateDriver) =>
        waitFor("the end of a search", () => {
          const view = driver.snapshot();
          return view.phase === "idle" && view.checkedAt !== null;
        });
      await first.initialize();
      await first.check(true);
      await searched(first);
      await waitFor("the updater at rest", () => first.ownerHandoffSafe());
      desk.link.kill();
      await desk.restarted(1);
      await waitFor("the engine it is given", () =>
        desk.updates.cores.includes(desk.core().updates),
      );
      expect(desk.updates.cores).toHaveLength(1);
      expect(first.snapshot()).toMatchObject({
        phase: "unavailable",
        code: "UPDATE_RESTART_REQUIRED",
      });
      expect(recover).toHaveBeenCalledTimes(1);
      const next = first.successor(desk.updates.cores[0]!)!;
      await next.initialize();
      expect(recover).toHaveBeenCalledTimes(2);
      expect(next.snapshot()).toMatchObject({ phase: "idle", checkedAt: null });
      expect(discover).toHaveBeenCalledTimes(1);
      await next.check(true);
      await searched(next);
      expect(discover).toHaveBeenCalledTimes(2);
      await next.close();
      await back(mac, desk);
      return desk;
    }),
  60_000,
);

it(
  "asks GitHub nothing over the next engine while the records hold a package",
  () =>
    connectedMac(async (mac, desk) => {
      const digest = (of: string) => of.repeat(64);
      const update = {
        handle: "stage-a",
        manifest: {
          version: "2.0.0",
          buildId: digest("a"),
          archiveSha256: digest("b"),
          artifactSha256: digest("c"),
        },
      };
      const discover = vi.fn(async () => ({
        ok: true,
        release: null,
        declinedBuildId: null,
        choices: { skippedVersion: null, deferredVersion: null },
      }));
      const first = new UpdateDriver(desk.core().updates, {
        now: Date.now,
        publish: () => undefined,
        cancelPending: () => undefined,
        recover: async () => ({ ok: true, update }),
        discover,
      } as unknown as InstalledUpdaterPorts);
      const asksNothing = async (driver: UpdateDriver) => {
        await driver.initialize();
        await driver.scheduledCheck();
        await driver.check(true);
        await waitFor("the updater at rest", () => driver.ownerHandoffSafe());
        expect(driver.snapshot()).toMatchObject({
          phase: "ready",
          version: "2.0.0",
        });
        expect(discover).not.toHaveBeenCalled();
      };
      await asksNothing(first);
      desk.link.kill();
      await desk.restarted(1);
      await waitFor("the engine it is given", () =>
        desk.updates.cores.includes(desk.core().updates),
      );
      const next = first.successor(desk.updates.cores[0]!)!;
      await asksNothing(next);
      await next.close();
      await back(mac, desk);
      return desk;
    }),
  60_000,
);

// What ChatGPT asks of the Mac goes over the connector's own socket. The engine
// is killed at parts of the time that one such call takes.
const calls: Record<
  string,
  Readonly<{
    ask: (
      desk: Desk,
      mac: Machine,
      operation: string,
    ) => Promise<Readonly<{ status: string }>>;
    /** How often what it asks was done. */
    times: (mac: Machine) => number;
  }>
> = {
  edit: {
    ask: async (desk, mac, operation) => {
      const app = await desk.member();
      const bridge = new ConnectorMutationBridge(
        app.stream,
        app.opened,
        app.stream.verifiedContext,
      );
      return bridge.edit(
        {
          workspaceId: folder(desk),
          relativePath: "note.md",
          expectedSHA256: createHash("sha256").update(note(mac)).digest("hex"),
          edits: [{ oldText: "two\n", newText: "one\ntwo\n" }],
        } as never,
        operation,
        app.call(),
      );
    },
    times: (mac) => note(mac).split("one\n").length - 2,
  },
  command: {
    ask: async (desk, _, operation) => {
      const app = await desk.member();
      const bridge = new ConnectorProcessBridge(
        app.stream,
        app.opened,
        app.stream.verifiedContext,
      );
      return bridge.start(
        {
          workspaceId: folder(desk),
          relativeCwd: ".",
          command: "echo run >>runs",
          write: true,
        } as never,
        operation,
        app.call(),
      );
    },
    times: (mac) => {
      const file = path.join(mac.at("one"), "runs");
      return fs.existsSync(file)
        ? fs.readFileSync(file, "utf8").split("run\n").length - 1
        : 0;
    },
  },
};

it.for(Object.entries(calls))(
  "%s of ChatGPT",
  { timeout: 240_000 },
  async ([name, call], context) => {
    context.skip(
      name === "command" && process.platform !== "linux",
      "only the Linux fence gives an engine of a test a shell",
    );
    const wrong: string[] = [];
    await Promise.all(
      [0, 1, 2, 4, 8, 16, 32, 64].map(async (ms) => {
        const { mac, desk } = await ready({
          connected: true,
          prepare: async (own, one) => {
            if (name !== "command") return;
            const guide = folderGuide(
              one.settings(),
              build.buildId,
              folder(one),
              {
                commands: "workspace",
                filePolicy: "approved-roots-v1",
                gitHistoryApproved: false,
              },
            );
            const reply = await one.ask(guide);
            const settings = confirmedGuide(guide, reply);
            expect(settings.computer.commands).toBe("workspace");
            expect(settings.computer.filePolicy).toBe("approved-roots-v1");
            expect(reply.guide?.reconnected).toBe(true);
            await shown(own, one);
            expect(one.core().connection.seen?.running).toBe(true);
          },
        });
        try {
          const operation = randomUUID();
          setTimeout(() => desk.link.kill(), ms);
          const first = await call.ask(desk, mac, operation).then(
            ({ status }) => status,
            () => "unknown",
          );
          await desk.restarted(1);
          await shown(mac, desk);
          passed(await connects(mac, desk));
          const times = call.times(mac);
          expect(times, "done by one call").toBeLessThanOrEqual(1);
          if (first === "ok" && name === "edit")
            expect(times, "an answer of ok").toBe(1);
          if (first === "refused")
            expect(times, "an answer of refused").toBe(0);
          // The same operation again is no second one, and a new one is done.
          await call.ask(desk, mac, operation).catch(() => undefined);
          expect(call.times(mac), "the same once more").toBeLessThanOrEqual(1);
          const had = call.times(mac);
          const next = await call.ask(desk, mac, randomUUID());
          expect(next, "the next").toMatchObject({ status: "ok" });
          await waitFor("the next to be done", () => call.times(mac) > had);
          expect(await desk.quit(), "a clean Quit").toBe(true);
        } catch (error) {
          wrong.push(
            `${ms} ms: ${error instanceof Error ? error.message : String(error)}`,
          );
        } finally {
          await desk.crash().catch(() => undefined);
          mac.remove();
        }
      }),
    );
    expect(wrong.sort(), "after a kill at").toEqual([]);
  },
);
