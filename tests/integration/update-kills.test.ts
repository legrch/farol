// An installed update on disposable Linux machines: the desktop's own code as a
// process of its own, the real Go helper, a GitHub that is a folder. The app,
// the helper and the engine's one short publisher are killed at every durable
// step, one kill a machine, alone and with the other process right after. The
// owner then does only what the window offers. What the machines have in place
// of macOS is said in tests/support/update-desk/desk.ts, so codesign, open,
// renamex_np, LaunchServices and lsof are not shown here.
import fs from "node:fs";
import path from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { afterAll, beforeAll, describe, expect, it } from "vitest";

import { buildDesk, releases, type Desk } from "../support/update-desk/desk";
import {
  createMachine,
  scratch,
  type Machine,
} from "../support/update-desk/machine";

type App = ReturnType<Machine["start"]>;

/** The durable steps of the Go half; its other checkpoints leave the same disk. */
const DURABLE =
  /(create-after|publish-before|rename-after|ack-before|exchange-before|exchange-after|rename-before|move-sync-after|open-before|open-after) \d+$/u;

/** One place of each kind a kill can leave behind: the first two of a step the
 * app repeats, the first four of one the helper repeats, its writes of the same
 * record among them. */
const places = (trace: readonly string[]) =>
  trace.filter((line) => {
    const app = line.startsWith("app");
    const count = Number(line.slice(line.lastIndexOf(" ") + 1));
    return app ? count <= 2 : DURABLE.test(line) && count <= 4;
  });

/** The places where the other process is alive too, to be killed right after. */
function together(found: readonly string[]) {
  const spawned = found.findIndex((line) => / spawned run-live/u.test(line));
  const settled = found.findIndex((line) =>
    /^app2 (rename|unlink) installed-updates\/(ready|last-update)/u.test(line),
  );
  return found.slice(spawned, settled < 0 ? undefined : settled + 2);
}

/** What an undisturbed update must pass through, so that an empty list fails. */
const MUST = [
  /^app1 request releases/u,
  /^app1 request Farol-.*\.zip/u,
  /^app1 rename installed-updates\/ready\.json/u,
  /^app1 spawned run-live-release-helper/u,
  /^publish-installed-slot-binding binding-/u,
  /^run-live-release-helper journal-rename-after/u,
  /^run-live-release-helper exchange-after/u,
  /^run-live-release-helper open-before/u,
  /^app2 /u,
];

const helpers = (mac: Machine) =>
  mac
    .processes()
    .filter(({ command }) => command.some((part) => /release-/u.test(part)));
const killAll = (found: readonly Readonly<{ pid: number }>[]) => {
  for (const { pid } of found)
    try {
      process.kill(pid, "SIGKILL");
    } catch {
      // ended meanwhile
    }
};
const read = (file: string) =>
  fs.existsSync(file) ? fs.readFileSync(file, "utf8") : null;

/**
 * The owner: opens Farol when nothing is on the screen, as LaunchServices does
 * when the helper asked for it, and presses only what the window offers, until
 * the new release runs and is at rest. Returns what did not hold.
 */
async function owner(
  mac: Machine,
  kill?: Readonly<{ place: string; both: boolean }>,
) {
  const wrong: string[] = [];
  const said: string[] = [];
  const sentinel = path.join(mac.profile, "farol-state/owner-note");
  fs.writeFileSync(sentinel, "the owner's\n", { mode: 0o600 });
  if (kill) fs.writeFileSync(mac.at("kill"), kill.place);
  let pending = kill !== undefined;
  let app: App | null = null;
  let consumed = 0;
  let downloads = 0;
  let restarts = 0;
  let checks = 0;
  const end = performance.now() + 60_000;
  let installed = "old";
  const press = (to: App, command: object) => {
    said.push(JSON.stringify(command));
    return to.command(command);
  };
  for (;;) {
    if (performance.now() > end) {
      wrong.push(
        `never at rest: ${JSON.stringify(app?.view() ?? null)}, ${installed}`,
      );
      break;
    }
    if (pending && !fs.existsSync(mac.at("kill"))) {
      pending = false;
      if (kill!.both) {
        // The other of the two, right after: the helper after the app, the app
        // after the helper.
        if (kill!.place.startsWith("app")) killAll(helpers(mac));
        else app?.kill();
        if (app) await Promise.race([app.exited, delay(2_000)]);
      }
    }
    if (app === null || app.ended) {
      // With nothing running that could change it, the slot holds one whole
      // app, and it is the one that is opened.
      if (helpers(mac).length === 0) {
        installed = await mac.installed();
        if (installed !== "old" && installed !== "new") {
          wrong.push(`the slot holds ${installed}`);
          break;
        }
      }
      const asked = mac.opened()[consumed];
      if (asked) {
        consumed++;
        app = mac.start(asked.slice(asked.indexOf("--args") + 1));
      } else if (helpers(mac).length === 0) app = mac.start();
      else await delay(20);
      continue;
    }
    if (!app.messages.some((message) => message.started)) {
      const failed = app.messages.find((message) => message.failed);
      if (failed) {
        wrong.push(`the app does not open: ${failed.failed}`);
        break;
      }
      await delay(20);
      continue;
    }
    const view = app.view();
    if (view?.phase === "idle") {
      if (mac.running() === releases.new.version) {
        if (helpers(mac).length === 0) break;
        await delay(20);
      } else if (checks++ < 4) await press(app, { kind: "check" });
      else {
        wrong.push("idle on the old release after four checks");
        break;
      }
    } else if (view?.phase === "available") {
      if (downloads++ < 3) await press(app, { kind: "download" });
      else {
        wrong.push("offered again after three downloads");
        break;
      }
    } else if (view?.phase === "ready") {
      if (restarts++ < 3) {
        await press(app, { kind: "restart" });
        if (!app.ended && app.view()?.phase === "ready")
          await press(app, {
            kind: "restart-confirmed",
            version: releases.new.version,
          });
      } else {
        wrong.push(`still ready after three Restarts: ${view.blockedBy}`);
        break;
      }
    } else if (view?.phase === "failed") {
      said.push(`failed ${view.code} recovery=${view.recoveryRequired}`);
      // A quit and a new start is what every failure leaves possible.
      if (checks++ < 4) await press(app, { kind: "check" });
      else if (checks < 8) {
        app.quit();
        await Promise.race([app.exited, delay(10_000)]);
      } else {
        wrong.push(`stays failed: ${view.code}`);
        break;
      }
      await delay(100);
    } else await delay(20);
  }
  if (app && !app.ended) {
    app.quit();
    await Promise.race([app.exited, delay(10_000)]);
    if (!app.ended) wrong.push("the app does not quit");
  }
  await delay(200);
  const left = mac.processes();
  if (left.length)
    wrong.push(`left running: ${left.map((one) => one.command.join(" "))}`);
  if ((await mac.installed()) !== "new" && !wrong.length)
    wrong.push("the new release was never installed");
  if (read(sentinel) !== "the owner's\n")
    wrong.push("the owner's file changed");
  const receipt = read(
    path.join(mac.profile, "installed-updates/last-update.json"),
  );
  if (receipt) {
    const saved = JSON.parse(receipt) as {
      phase: string;
      runningBuildId?: string;
    };
    const running = (await mac.installed()) === "new" ? "new" : "old";
    if (
      saved.phase === "completed" &&
      saved.runningBuildId !== desk_(running).identity.buildId
    )
      wrong.push("the receipt names a build that does not run");
  }
  const trace = mac.trace();
  const exchanges = trace.filter((line) => / exchange-after /u.test(line));
  if (exchanges.length > restarts)
    wrong.push(`${exchanges.length} exchanges for ${restarts} Restarts`);
  if (mac.opened().length > restarts)
    wrong.push(`${mac.opened().length} opens for ${restarts} Restarts`);
  const fetched = mac.requests().filter((url) => url.endsWith(".zip")).length;
  if (fetched > downloads)
    wrong.push(`${fetched} downloads, ${downloads} asked for`);
  return { wrong, said };
}

let built: Desk;
const desk_ = (release: "old" | "new") => built.images[release];

describe.runIf(process.platform === "linux")("an installed update", () => {
  let directory = "";
  let found: string[] = [];
  beforeAll(async () => {
    directory = scratch("desk-");
    built = await buildDesk(directory);
  }, 600_000);
  afterAll(() => {
    fs.rmSync(directory, { recursive: true, force: true, maxRetries: 5 });
  });

  it("goes through check, download, Restart, exchange and first start", async () => {
    const mac = createMachine(built);
    try {
      const { wrong, said } = await owner(mac);
      found = places(mac.trace());
      console.log(found.join("\n"));
      expect({ wrong, said }).toEqual({
        wrong: [],
        said: ['{"kind":"check"}', '{"kind":"download"}', '{"kind":"restart"}'],
      });
      for (const step of MUST)
        expect(
          found.some((place) => step.test(place)),
          `${step}`,
        ).toBe(true);
    } catch (error) {
      console.log(mac.story());
      throw error;
    } finally {
      mac.remove();
    }
  }, 300_000);

  it("holds after a kill at each durable step, alone and in both orders", async () => {
    expect(found.length).toBeGreaterThan(MUST.length);
    const kills = [
      ...found.map((place) => ({ place, both: false })),
      ...together(found).map((place) => ({ place, both: true })),
    ];
    const wrong: string[] = [];
    let story = "";
    let next = 0;
    await Promise.all(
      Array.from({ length: 6 }, async () => {
        while (next < kills.length) {
          const kill = kills[next++]!;
          const mac = createMachine(built);
          try {
            const result = await owner(mac, kill);
            if (fs.existsSync(mac.at("kill")))
              result.wrong.push("the step was not reached");
            if (result.wrong.length) {
              wrong.push(
                `${kill.place}${kill.both ? " (both)" : ""}: ${result.wrong.join("; ")} [${result.said.join(" ")}]`,
              );
              story ||= mac.story();
            }
          } finally {
            mac.remove();
          }
        }
      }),
    );
    console.log(`${kills.length} kills`);
    if (wrong.length) console.log(story);
    expect(wrong.sort()).toEqual([]);
  }, 1_200_000);
});
