// An installed update on disposable Linux machines: the desktop's own code as a
// process of its own, the real Go engine and helper, a GitHub that is a folder.
// The app, its engine (including binding publication) and the helper are killed
// at durable boundaries, one kill per machine or with the other process killed
// right after. The owner then does only what the window offers,
// and ends on the new release, or on the old one where Farol cannot know what an
// ended process did. What the machines have in place of macOS is said in
// desk.ts, so codesign, open, renamex_np,
// LaunchServices and lsof are not shown here.
import fs from "node:fs";
import path from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { afterAll, beforeAll, describe, expect, it } from "vitest";

import { buildDesk, releases, type Desk } from "./desk";
import { createMachine, scratch, until, type Machine } from "./machine";

type App = ReturnType<Machine["start"]>;

function downloadChoice(app: App) {
  const view = app.view();
  if (view?.phase !== "available" || !view.offer)
    throw new Error("Missing displayed download offer");
  return { kind: "download", offer: view.offer };
}

/** The steps of the Go half that leave a disk of their own: what a sync or an
 * acknowledgement adds, a killed process cannot show. */
const DURABLE =
  /(binding-(create|file-close|link|unlink)-after|publish-before|rename-after|exchange-before|exchange-after|rename-before|open-before|open-after) \d+$/u;

/** One place of each kind a kill can leave behind: the first two of a step that
 * the app or its engine repeats, but every write of the record that says how far
 * it is, and every one of the helper, whose repeated step is the next phase of
 * its journal. */
const places = (trace: readonly string[]) =>
  trace.filter((line) => {
    const count = Number(line.slice(line.lastIndexOf(" ") + 1));
    if (/^(app|serve)\d/u.test(line))
      return count <= 2 || / (installed-updates\/)?ready\.json /u.test(line);
    return DURABLE.test(line);
  });

/** The places where the other process is alive too, to be killed right after. */
function together(found: readonly string[]) {
  const spawned = found.findIndex((line) => / spawned run-live/u.test(line));
  const settled = found.findIndex((line) =>
    /^serve2 (rename|unlink) (ready|last-update)\.json/u.test(line),
  );
  return found.slice(spawned, settled < 0 ? undefined : settled + 2);
}

/** What an undisturbed update must pass through, so that an empty list fails. */
const MUST = [
  /^serve1 request releases/u,
  /^serve1 rename download-pending\.json/u,
  /^serve1 request Farol-.*\.zip/u,
  /^serve1 body Farol-.*\.zip/u,
  /^serve1 write ready\.json 1$/u, // before creating the offer
  /^serve1 rename ready\.json 1$/u, // the offer
  /^serve1 retire download-pending\.json 1$/u, // the offer is durable
  /^serve1 rename ready\.json 2$/u, // the preparation
  /^serve1 rename-before 1$/u, // exclusive staging of the verified application
  /^serve1 rename-after 1$/u,
  /^serve1 unlink lease\.json/u,
  /^serve1 rmdir extraction/u,
  /^serve1 rename ready\.json 3$/u, // the dispatch intent
  /^serve1 write ready\.json 4$/u, // before the PID is durable
  /^serve1 rename ready\.json 4$/u, // original PID
  /^serve1 rename ready\.json 5$/u, // process start
  /^serve1 spawned run-live-release-helper/u,
  /^serve1 mkdir operation 1$/u,
  /^serve1 binding-link-after/u,
  /^run-live-release-helper journal-rename-after 5$/u,
  /^run-live-release-helper exchange-after/u,
  /^run-live-release-helper open-before/u,
  /^serve2 rename last-update\.json/u,
  /^serve2 retire ready\.json 1$/u,
  /^serve2 request releases/u,
  /^serve2 write image removal/u,
  /^serve2 publish image removal/u,
  /^serve2 rename image/u,
  /^serve2 rm image/u,
  /^serve2 unlink image removal/u,
];

/**
 * Where a kill leaves an outcome that Farol does not guess at
 * (docs/installed-update-runtime.md): the old release stays, runs and says this
 * code, asks nothing of GitHub and starts no second helper. A folder whose
 * first lease was written and has no name yet is given up after a day; the others
 * stay.
 */
const FENCED = [
  {
    // The extraction holds a lease that has no name yet. Before that it holds
    // nothing, and goes at once.
    place: /^serve\d rename lease\.json\.0\.tmp /u,
    code: "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
    day: true,
  },
  {
    // The lease says that an extractor is being started, and names none.
    place: /^serve\d (write|rename) lease\.json\.[25]\.tmp /u,
    code: "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
    day: false,
  },
  {
    // The helper is wanted, and no record names its process yet.
    // Both hooks run before the rename that first publishes the PID.
    place:
      / (spawn(ed)? run-live-release-helper|(write|rename) ready\.json 4$)/u,
    code: "UPDATE_HELPER_EXIT_UNCONFIRMED",
    day: false,
  },
] as const;

/** A day passes for what an interrupted verifier left. */
function age(mac: Machine) {
  const updates = path.join(mac.profile, "installed-updates");
  const then = Date.now() / 1000 - 25 * 3600;
  for (const name of fs.readdirSync(updates, { recursive: true }) as string[])
    if (/^farol-update-verify-[^/]+$/u.test(path.basename(name)))
      fs.utimesSync(path.join(updates, name), then, then);
}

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
/** Every copy of an app below the update folder, and the record of its removal. One
 * that was cut short before it had its name stays. */
const images = (mac: Machine) => {
  const updates = path.join(mac.profile, "installed-updates");
  return fs.readdirSync(updates).flatMap((folder) =>
    /^[0-9a-f]{32}$|^installed-execution$/u.test(folder)
      ? fs
          .readdirSync(path.join(updates, folder))
          .filter((name) =>
            /\.app$|^[0-9a-f]{64}$|^\.spent-[0-9a-f]{32}(\.json)?$/u.test(name),
          )
          .map((name) => `${folder}/${name}`)
      : [],
  );
};
const read = (file: string) =>
  fs.existsSync(file) ? fs.readFileSync(file, "utf8") : null;

/** What may ask GitHub for its releases: a launch, or a check of the owner in
 * it. `bare` is a launch that began without a baseline, `from` a place in the
 * trace. */
type Asking = Readonly<{
  who: string;
  launch: number;
  bare: boolean;
  from: number;
}>;

/**
 * Each of them searches once, whatever another one left unused. The first
 * search of a bare launch also looks up the release that it is itself
 * (docs/installed-update-runtime.md): that request comes before its record.
 */
function repeated(trace: readonly string[], askings: readonly Asking[]) {
  return askings.flatMap(({ who, launch, bare, from }, at) => {
    const next = askings[at + 1];
    const to = next?.launch === launch ? next.from : trace.length;
    const asked = (by: string) =>
      trace
        .slice(from, to)
        .filter((line) => line.startsWith(`${by}${launch} request releases?`))
        .length;
    // The desktop looks up what it is itself; the engine searches.
    const found = { lookups: asked("app"), searches: asked("serve") };
    return found.lookups > (bare ? 1 : 0) || found.searches > 1
      ? [
          `${who} asked GitHub again, trace ${from} to ${to}: ${JSON.stringify(found)}`,
        ]
      : [];
  });
}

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
  // Why a Restart was not taken at once: a confirmed one follows it.
  const held: string[] = [];
  const sentinel = path.join(mac.profile, "farol-state/owner-note");
  fs.writeFileSync(sentinel, "the owner's\n", { mode: 0o600 });
  if (kill) fs.writeFileSync(mac.at("kill"), kill.place);
  const fence = kill && FENCED.find(({ place }) => place.test(kill.place));
  // How often a launch met the fence, and what GitHub had been asked by then.
  let met = 0;
  let asked = 0;
  let pending = kill !== undefined;
  // The launch whose engine is killed while the app goes on.
  const lostEngine = Number(/^serve(\d+) /u.exec(kill?.place ?? "")?.[1] ?? 0);
  let reopened = false;
  let app: App | null = null;
  let consumed = 0;
  const askings: Asking[] = [];
  let downloads = 0;
  let restarts = 0;
  let checks = 0;
  // The new release is at rest after the check its launch makes, and that check
  // shows only once the engine took it: idle alone may come before it. With a
  // kill the owner stays for its place, and a place that never comes fails.
  const settled = () =>
    kill
      ? !pending
      : mac.trace().some((line) => /^serve2 request releases/u.test(line));
  // By then nothing of an earlier version may be left either. What a process
  // that was killed late still held goes at the next start.
  let idleSince = 0;
  let cleared = 0;
  const end = performance.now() + 60_000;
  let installed = "old";
  const press = (to: App, command: object) => {
    said.push(JSON.stringify(command));
    const last = askings.at(-1)!;
    if (said.at(-1) === '{"kind":"check"}')
      askings.push({
        ...last,
        who: `check ${askings.filter((one) => one.launch === last.launch).length} of launch ${last.launch}`,
        from: mac.trace().length,
      });
    return to.command(command);
  };
  for (;;) {
    if (performance.now() > end) {
      wrong.push(
        `never at rest: ${JSON.stringify(app?.view() ?? null)}, ${installed}, ${images(mac).join(" ")}`,
      );
      break;
    }
    if (pending && !fs.existsSync(mac.at("kill"))) {
      pending = false;
      if (kill!.both) {
        // The other of the two, right after: the helper after the app, the app
        // after the helper.
        if (/^app/u.test(kill!.place)) killAll(helpers(mac));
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
      const launch = (askings.at(-1)?.launch ?? 0) + 1;
      const begins: Asking = {
        who: `launch ${launch}`,
        launch,
        bare: !fs.existsSync(
          path.join(mac.profile, "installed-updates/adopted-baseline.json"),
        ),
        from: mac.trace().length,
      };
      // Whether a helper runs is asked first: it writes what it opens before it
      // ends, so with none left the list below is whole.
      const alone = helpers(mac).length === 0;
      const opened = mac.opened()[consumed];
      if (opened) {
        consumed++;
        app = mac.start(opened.slice(opened.indexOf("--args") + 1));
      } else if (alone) app = mac.start();
      else {
        await delay(20);
        continue;
      }
      askings.push(begins);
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
        if (helpers(mac).length === 0 && settled()) {
          if (images(mac).length === 0) break;
          idleSince ||= performance.now();
          if (performance.now() - idleSince > 8_000 && cleared++ < 1) {
            idleSince = 0;
            app.quit();
            await Promise.race([app.exited, delay(10_000)]);
            continue;
          }
        }
        await delay(20);
      } else if (checks++ < 4) await press(app, { kind: "check" });
      else {
        wrong.push("idle on the old release after four checks");
        break;
      }
    } else if (view?.phase === "available") {
      if (downloads++ < 3) await press(app, downloadChoice(app));
      else {
        wrong.push("offered again after three downloads");
        break;
      }
    } else if (view?.phase === "ready") {
      if (view.blockedBy === "UPDATE_WORK_PENDING" && lostEngine && !reopened) {
        // The Quit without an engine confirmed no drain. One with it does.
        reopened = true;
        app.quit();
        await Promise.race([app.exited, delay(10_000)]);
      } else if (restarts++ < 3) {
        await press(app, { kind: "restart" });
        const after = app.ended ? null : app.view();
        if (after?.phase === "ready") {
          held.push(String(after.blockedBy));
          await press(app, {
            kind: "restart-confirmed",
            version: releases.new.version,
          });
        }
      } else {
        wrong.push(`still ready after three Restarts: ${view.blockedBy}`);
        break;
      }
    } else if (view?.phase === "failed" || view?.phase === "unavailable") {
      said.push(`failed ${view.code} recovery=${view.recoveryRequired}`);
      if (lostEngine && askings.at(-1)!.launch === lostEngine && !pending) {
        // What the lost engine left is judged at the next launch, not here.
        app.quit();
        await Promise.race([app.exited, delay(10_000)]);
        continue;
      }
      if (
        fence &&
        view.code === fence.code &&
        view.recoveryRequired &&
        met < 2
      ) {
        // A second launch says the same.
        if (met++ === 0) asked = mac.requests().length;
        else if (!fence.day) break;
        app.quit();
        await Promise.race([app.exited, delay(10_000)]);
        if (met === 2) age(mac);
        continue;
      }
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
  if (fence && met < 2) wrong.push(`${fence.code} was not said twice`);
  const stays = fence !== undefined && !fence.day;
  if (stays && mac.requests().length > asked)
    wrong.push("GitHub was asked again behind an unknown outcome");
  const last = await mac.installed();
  if (last !== (stays ? "old" : "new") && !wrong.length)
    wrong.push(`the slot holds ${last} at the end`);
  if (read(sentinel) !== "the owner's\n")
    wrong.push("the owner's file changed");
  if (!kill && cleared) wrong.push("the images went only at a second start");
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
  wrong.push(...repeated(trace, askings));
  const fetched = mac.requests().filter((url) => url.endsWith(".zip")).length;
  if (fetched > downloads)
    wrong.push(`${fetched} downloads, ${downloads} asked for`);
  return { wrong, said, held };
}

// Together shorter than the group's own limit (tooling/test-scope-plan.mjs), so
// that this suite ends itself and says what it did not run.
const BUILD_MS = 140_000;
const FIRST_MS = 75_000;
const FAULT_MS = 30_000;
/** The half without the three other cases has their time too. */
const KILLS_MS = { alone: 630_000, together: 540_000 };
/** No kill starts this near the end: one that never rests takes its minute and a
 * Quit. */
const LAST_KILL_MS = 90_000;
const ENOUGH_FAILURES = 5;

let built: Desk;
const desk_ = (release: "old" | "new") => built.images[release];

/** The suite in two halves, each on a hosted machine of its own: a kill alone at
 * each place, or with the other process killed right after, and the cases without
 * a kill. A half tries every place that it finds itself, so nothing depends on two
 * machines finding the same ones. */
export function updateKills(kind: "alone" | "together"): void {
  const alone = kind === "alone";
  // One search for every launch and check in all, and still launch 2 repeats one.
  it.runIf(alone)(
    "sees a repeated search behind a launch that was killed before its own",
    () => {
      const search = (launch: number, nth: number, by = "serve") =>
        `${by}${launch} request releases?per_page=100 ${nth}`;
      const record = "app2 rename installed-updates/adopted-baseline.json 1";
      const asking = (
        who: string,
        launch: number,
        bare: boolean,
        from: number,
      ) => ({
        who,
        launch,
        bare,
        from,
      });
      const trace = [
        "app1 mkdir installed-updates 1",
        search(2, 1, "app"),
        record,
        search(2, 1),
        search(2, 2),
        search(3, 1),
        search(3, 2),
      ];
      const askings = [
        asking("launch 1", 1, true, 0),
        asking("launch 2", 2, true, 1),
        asking("launch 3", 3, false, 5),
        asking("check 1 of launch 3", 3, false, 6),
      ];
      expect(repeated(trace, askings)).toEqual([
        'launch 2 asked GitHub again, trace 1 to 7: {"lookups":1,"searches":2}',
      ]);
      const once = trace.map((line, at) => (at === 4 ? "app2 other 1" : line));
      expect(repeated(once, askings)).toEqual([]);
    },
  );

  it.runIf(!alone)("kills both from the dispatch to the settled record", () => {
    const trace = [
      "serve1 rename ready.json 3",
      "serve1 spawned run-live-release-helper 1",
      "run-live-release-helper exchange-after 1",
      "serve2 rename last-update.json 1",
      "serve2 retire ready.json 1",
      "serve2 rm image 1",
    ];
    expect(together(trace)).toEqual(trace.slice(1, 5));
  });

  describe.runIf(process.platform === "linux")("an installed update", () => {
    let directory = "";
    let found: string[] = [];
    beforeAll(async () => {
      directory = scratch("desk-");
      built = await buildDesk(directory);
    }, BUILD_MS);
    afterAll(() => {
      fs.rmSync(directory, { recursive: true, force: true, maxRetries: 5 });
    });

    it(
      "goes through check, download, Restart, exchange and first start",
      async () => {
        const mac = createMachine(built);
        try {
          const { wrong, said, held } = await owner(mac);
          found = places(mac.trace());
          console.log(found.join("\n"));
          // The launch checks by itself; the owner may come before its answer.
          const pressed = said
            .map((command) => JSON.parse(command).kind)
            .filter((kind) => kind !== "check");
          expect({ wrong, held, pressed }).toEqual({
            wrong: [],
            held: [],
            pressed: ["download", "restart"],
          });
          for (const step of MUST)
            expect(
              found.some((place) => step.test(place)),
              `${step}`,
            ).toBe(true);
          // Receipt publication precedes retirement, and image cleanup follows it.
          const settlement = [
            "serve2 write last-update.json 1",
            "serve2 rename last-update.json 1",
            "serve2 retire ready.json 1",
            "serve2 write image removal 1",
            "serve2 publish image removal 1",
            "serve2 rename image 1",
            "serve2 rm image 1",
            "serve2 unlink image removal 1",
          ];
          const positions = settlement.map((step) => found.indexOf(step));
          expect(positions.every((at) => at >= 0)).toBe(true);
          expect(positions).toEqual([...positions].sort((a, b) => a - b));
          const updates = path.join(mac.profile, "installed-updates");
          expect(fs.existsSync(path.join(updates, "ready.json"))).toBe(false);
          expect(
            fs
              .readdirSync(updates)
              .filter((name) => name.startsWith(".retiring-record-")),
          ).toEqual([]);
        } catch (error) {
          console.log(mac.story());
          throw error;
        } finally {
          mac.remove();
        }
      },
      FIRST_MS,
    );

    /** An app of a machine whose GitHub offers the new release. */
    async function offered(mac: Machine) {
      const app = mac.start();
      await app.started();
      await app.shows("the update", ({ phase }) => phase === "available");
      return app;
    }

    it.runIf(!alone).each([
      [
        "an archive with another digest",
        "UPDATE_CHECKSUM_MISMATCH",
        (mac: Machine) => {
          const name = fs
            .readdirSync(mac.at("github"))
            .find((one) => one.includes(releases.new.version + "-darwin"))!;
          const file = mac.at("github", name);
          const right = fs.readlinkSync(file);
          const bytes = fs.readFileSync(right);
          bytes[bytes.length - 1]! ^= 1;
          fs.unlinkSync(file);
          fs.writeFileSync(file, bytes);
          return () => {
            fs.unlinkSync(file);
            fs.symlinkSync(right, file);
          };
        },
      ],
      [
        "a transfer that is cut",
        "UPDATE_INTERRUPTED",
        (mac: Machine) => {
          fs.writeFileSync(mac.at("cut"), "");
          return () => fs.unlinkSync(mac.at("cut"));
        },
      ],
    ])(
      "refuses %s, keeps nothing of it, and takes the right one after",
      async (_name, code, spoil) => {
        const mac = createMachine(built);
        try {
          const mend = spoil(mac);
          const app = await offered(mac);
          await app.command(downloadChoice(app));
          expect(app.view()).toMatchObject({ phase: "failed", code });
          expect(app.view()!.recoveryRequired ?? false).toBe(false);
          const updates = path.join(mac.profile, "installed-updates");
          expect(
            fs
              .readdirSync(updates)
              .filter((name) => /^download-|^ready\.json$/u.test(name)),
          ).toEqual([]);
          mend();
          await app.command({ kind: "check" });
          await app.command(downloadChoice(app));
          expect(app.view()).toMatchObject({ phase: "ready" });
          expect(await mac.installed()).toBe("old");
        } catch (error) {
          console.log(mac.story());
          throw error;
        } finally {
          mac.remove();
        }
      },
      FAULT_MS,
    );

    // Electron lets one Farol run. Behind that lock, a second one does not open
    // while the first lives, nor while an engine that outlived its app has the profile.
    it.runIf(!alone)(
      "leaves a download alone that another engine still makes",
      async () => {
        const mac = createMachine(built);
        try {
          const place = found.find((line) => /^serve1 body /u.test(line))!;
          const app = await offered(mac);
          const engine = mac
            .processes()
            .find(({ command }) => command.includes("serve"))!;
          fs.writeFileSync(mac.at("kill"), `hold ${place}`);
          app.send(downloadChoice(app));
          await until("the engine holds", () => !fs.existsSync(mac.at("kill")));
          const updates = path.join(mac.profile, "installed-updates");
          const folders = () =>
            fs.readdirSync(updates).filter((name) => /^download-/u.test(name));
          const kept = folders();
          const pending = read(path.join(updates, "download-pending.json"));
          const untouched = () => {
            expect(folders()).toEqual(kept);
            expect(read(path.join(updates, "download-pending.json"))).toBe(
              pending,
            );
          };

          const second = mac.start();
          await expect(second.started()).rejects.toThrow(
            "FRESH_START_CURRENT_OWNER_UNCONFIRMED",
          );
          await second.exited;
          untouched();

          app.kill();
          await app.exited;
          const orphaned = mac.start();
          await expect(orphaned.started()).rejects.toThrow("GO_CORE_UNKNOWN");
          await orphaned.exited;
          untouched();

          // The engine ends, and the next launch clears what it left.
          process.kill(engine.pid, "SIGKILL");
          const next = await offered(mac);
          expect(folders()).toEqual([]);
          await next.command(downloadChoice(next));
          expect(next.view()).toMatchObject({ phase: "ready" });
          next.quit();
          await next.exited;
        } catch (error) {
          console.log(mac.story());
          throw error;
        } finally {
          mac.remove();
        }
      },
      FAULT_MS,
    );

    it(
      `holds after a kill at each place, ${alone ? "alone" : "in both orders"}`,
      async () => {
        expect(found.length).toBeGreaterThan(MUST.length);
        const kills = alone
          ? found.map((place) => ({ place, both: false }))
          : together(found).map((place) => ({ place, both: true }));
        expect(kills.length).toBeGreaterThan(0);
        const wrong: string[] = [];
        let story = "";
        let next = 0;
        const began = performance.now();
        const goesOn = () =>
          next < kills.length &&
          wrong.length < ENOUGH_FAILURES &&
          performance.now() - began < KILLS_MS[kind] - LAST_KILL_MS;
        await Promise.all(
          Array.from({ length: 8 }, async () => {
            while (goesOn()) {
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
        if (next < kills.length)
          wrong.push(`not run: ${kills.length - next} kills`);
        const seconds = Math.round((performance.now() - began) / 1000);
        console.log(`${next} of ${kills.length} kills in ${seconds} s`);
        if (wrong.length) console.log(story);
        expect(wrong.sort()).toEqual([]);
      },
      KILLS_MS[kind],
    );
  });
}
