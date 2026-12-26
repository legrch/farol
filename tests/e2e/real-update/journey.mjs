// A real update of a real package on a disposable hosted Mac. See
// docs/development/ci.md, "A real update on a hosted Mac".
//   node tests/e2e/real-update/journey.mjs probe
//   node tests/e2e/real-update/journey.mjs update <folder of packages>
// The folder holds one folder for each new version, oldest first, with the
// three files that tooling/prepare-release-archive.py wrote.
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import * as mac from "./mac.mjs";

const OLD = {
  tag: "v0.5.34",
  archiveSha256:
    "7784ba25ee6a16cdf9c1c733304d06ee364609e8eec52d0f63027b7912622d25",
};
const { say, until } = mac;
const HELPER = /run-[a-z]+-release-helper/u;

async function prepare() {
  const work = fs.mkdtempSync(
    path.join(process.env.RUNNER_TEMP, "real-update-"),
  );
  const tool = mac.windowTool(mac.buildWindowTool(work));
  say(`accessibility allowed: ${tool.trusted()}`);
  mac.recordGithub(work, OLD.tag);
  const old = path.join(work, OLD.tag);
  mac.downloadRelease(OLD.tag, old, OLD.archiveSha256);
  const releases = [mac.releaseOf(OLD.tag, old, false)];
  mac.publish(work, { releases });
  // The public command is `curl … install.sh | sh -s -- <version>`; this is the
  // same installer as that release's own tag holds it.
  const installer = path.join(work, "install-release.sh");
  fs.writeFileSync(
    installer,
    execFileSync("/usr/bin/git", [
      "show",
      `${OLD.tag}:scripts/install-release.sh`,
    ]),
  );
  say("installing with the public installer from the real GitHub");
  await install(tool, installer, OLD.tag.slice(1));
  mac.trustOwnAuthority(work);
  await mac.becomeGithub(work);
  return { work, window: tool, releases, heard: mac.requests(work).length };
}

/** The installer ends by opening Farol, which is then quit from its menu. */
async function install(window, installer, version) {
  execFileSync("/bin/sh", [installer, version], {
    stdio: "inherit",
    env: mac.session(),
  });
  mac.sayInstalled();
  await runs(window, version);
  await mac.quit(window);
  mac.sayRecords();
}

const askedForReleases = (work, from) =>
  mac
    .requests(work)
    .slice(from)
    .find(
      (event) =>
        event.host === "api.github.com" && event.agent === "Farol-Update/1",
    );

/** Installs the public release, opens it and hears it ask for releases. */
async function probe() {
  const { work, window, heard: before } = await prepare();
  let heard = before;
  const look = async (what, extra) => {
    mac.open(extra);
    await until("the desktop runs", 60, () => mac.desktop());
    await until("it has a window", 120, () =>
      /^windows [1-9]/u.test(window.tree()),
    );
    let asked = null;
    try {
      asked = await until(`${what}: a request for the releases`, 45, () =>
        askedForReleases(work, heard),
      );
    } catch (error) {
      say(error.message);
    }
    window.sayTree(what);
    mac.sayProcesses();
    heard = mac.sayRequests(work, heard);
    return asked;
  };
  if (!(await look("trust of the keychain alone"))) {
    await mac.quit(window);
    const authority = path.join(work, "ca.pem");
    mac.sessionVariable("NODE_EXTRA_CA_CERTS", authority);
    if (!(await look("with NODE_EXTRA_CA_CERTS of the session")))
      throw new Error("NO_REQUEST_REACHED_THE_LOCAL_GITHUB");
  }
  await window.menu("Check for Updates…");
  await mac.pause(8000);
  window.sayTree("the window of updates");
  heard = mac.sayRequests(work, heard);
  await mac.quit(window);
  mac.sayRecords();
}

const OFFERS = ["Update available", "A new version is available"];
const TROUBLE = [
  "did not finish",
  "request failed",
  "didn’t finish",
  "needs attention",
  "needs recovery",
  "Recovery is blocked",
  "unconfirmed",
  "not confirmed",
];

/** The desktop with a window of its own, from the installed place. */
async function runs(window, version, except) {
  const app = await until("a desktop runs", 300, () => {
    const found = mac.desktop();
    return found && found.pid !== except ? found : null;
  });
  if (!app.launcher.startsWith(`${mac.APP}/`))
    throw new Error(`NOT_FROM_THE_INSTALLED_PLACE: ${app.launcher}`);
  await until("it has its main window", 300, () =>
    /^AXWindow\t\w+\tFarol$/mu.test(window.tree()),
  );
  const installed = mac.installedVersion();
  if (!installed.startsWith(`${version} `))
    throw new Error(`INSTALLED_VERSION: ${installed}`);
  say(`Farol ${installed} runs from ${mac.APP}, process ${app.pid}`);
  return app;
}

const REFUSED = "Installation has not started";

/** Shows every change of Farol's processes and of what its window says, until
 * another desktop runs. Where Farol refuses the restart and still offers it, the
 * button is pressed again, as a person would, at most five times. Only the
 * published version may refuse: nothing works in this profile. */
async function watchRestart(window, before, seconds = 900) {
  let refusals = 0;
  let shown = "";
  let said = "";
  const from = Date.now();
  for (;;) {
    const all = mac.farolProcesses();
    const line = all
      .map(({ pid, command }) => `${pid}:${kind(command)}`)
      .join(" ");
    if (line !== shown) say(`  now ${line || "nothing of Farol runs"}`);
    shown = line;
    const app = mac.desktop();
    if (app && app.pid !== before.pid) {
      say(`the new desktop came after ${(Date.now() - from) / 1000} s`);
      return app;
    }
    const words = app ? mac.aboutUpdates(window.tree()).join(" | ") : "";
    if (words && words !== said) say(`  says ${words.replaceAll("\t", " ")}`);
    said = words || said;
    if (words.includes(REFUSED)) {
      refusals += 1;
      say(`the restart was refused, time ${refusals}`);
      mac.sayOperations();
      if (!mac.installedVersion().startsWith(`${OLD.tag.slice(1)} `))
        throw new Error("REFUSED_WITHOUT_WORK");
      if (refusals === 5) throw new Error("ALWAYS_REFUSED");
      await mac.pause(10_000);
      await window.press("AXButton", "Install and Relaunch");
      await mac.pause(500);
    }
    if (Date.now() - from > seconds * 1000) return null;
    await mac.pause(250);
  }
}

function kind(command) {
  const part = /(run-[a-z-]+|publish-[a-z-]+|serve[a-z-]*)/u.exec(command);
  if (part) return part[1];
  const type = /--type=([a-z-]+)/u.exec(command);
  if (type) return type[1];
  if (command === "Farol" || command.includes("MacOS/Electron "))
    return "desktop";
  return path.basename(command.split(" ")[0]);
}

async function openUpdates(window) {
  await window.menu("Check for Updates…");
  await window.shows(60, "Farol Updates");
}

async function offered(window, version) {
  await openUpdates(window);
  await until(`version ${version} is offered`, 90, () => {
    const tree = window.tree();
    return (
      tree.includes("Download Update") &&
      tree.includes(version) &&
      OFFERS.some((title) => tree.includes(title))
    );
  });
}

async function download(window) {
  await window.press("AXButton", "Download Update");
  await until("it is downloaded and verified", 900, () => {
    const tree = window.tree();
    if (tree.includes("did not finish")) {
      window.sayTree("the download ended");
      throw new Error("DOWNLOAD_FAILED");
    }
    return tree.includes("Install and Relaunch");
  });
}

/** The version runs, nothing is left open, and no application is left but the
 * installed one and the image it runs from. */
async function settled(window, to) {
  await runs(window, to);
  await until("the records are settled", 180, () => {
    const last = mac.readRecord("last-update.json");
    return last?.phase === "completed" && last.operation?.target.version === to;
  });
  const last = mac.readRecord("last-update.json");
  const own = `installed-execution/${last.operation.target.digest}/Farol.app`;
  // Farol removes the others behind its start.
  let left = [];
  try {
    await until("no earlier application is left", 180, () => {
      left = mac.applicationsLeft();
      return left.every((name) => name === own);
    });
  } finally {
    say(`applications below the updates: ${left.join(", ") || "none"}`);
  }
  if (fs.existsSync(path.join(mac.updates, "download-pending.json")))
    throw new Error("DOWNLOAD_RECORD_LEFT");
}

async function clean(window, version, work, heard) {
  await openUpdates(window);
  await window.shows(90, "You’re up to date");
  window.sayTree(`Farol ${version}`);
  const tree = window.tree();
  const trouble = TROUBLE.filter((words) => tree.includes(words));
  if (trouble.length) throw new Error(`TROUBLE_SHOWN: ${trouble.join(", ")}`);
  return mac.sayRequests(work, heard);
}

/** One update by the buttons of the window, and a second start after it. */
async function update(context, from, to, { killRestart = false } = {}) {
  const { window, work } = context;
  await offered(window, to);
  window.sayTree("the offer");
  if (killRestart) await downloadKilledOnce(context, from, to);
  else await download(window);
  window.sayTree("ready");
  context.heard = mac.sayRequests(work, context.heard);
  mac.sayRecords();
  if (killRestart) await restartKilled(context, from, to);
  else await restart(window);
  await settled(window, to);
  mac.sayProcesses();
  mac.sayInstalled();
  mac.sayRecords();
  context.heard = await clean(window, to, work, context.heard);
  await mac.quit(window);
  say("the second start");
  mac.open();
  await runs(window, to);
  await settled(window, to);
  context.heard = await clean(window, to, work, context.heard);
  mac.sayRecords();
}

function kill({ pid, command }) {
  process.kill(pid, "SIGKILL");
  say(`SIGKILL to ${pid} (${kind(command)})`);
}

/** The desktop dies in the middle of a slow download; the next start offers it
 * again, and the whole download then succeeds. */
async function downloadKilledOnce(context, from, to) {
  const { window, work, releases } = context;
  mac.publish(work, { releases, bytesPerSecond: 8_000_000 });
  const started = mac.archivesOnDisk();
  await window.press("AXButton", "Download Update");
  await until("a part of the archive is on the disk", 60, () =>
    Object.entries(mac.archivesOnDisk()).some(
      ([name, size]) => !(name in started) && size > 16_000_000,
    ),
  );
  mac.sayRecords();
  kill(mac.desktop());
  for (const seconds of [1, 4, 10]) {
    await mac.pause(seconds * 1000);
    mac.sayProcesses();
  }
  mac.sayRecords();
  context.heard = mac.sayRequests(work, context.heard);
  mac.publish(work, { releases });
  mac.open();
  await runs(window, from);
  await mac.pause(5000);
  window.sayTree("after the kill in the download");
  mac.sayRecords();
  await offered(window, to);
  await download(window);
}

/** The moments of a restart at which the desktop dies: its helper has only just
 * started, and its helper waits for it to quit. */
const restartKills = [
  [
    "the helper runs",
    () => mac.farolProcesses().some(({ command }) => HELPER.test(command)),
  ],
  [
    "the helper waits for the exit",
    () => {
      const id = mac.readRecord("ready.json")?.operation?.operationId;
      return id && mac.helperLog(id).includes('"waiting_for_exit"');
    },
  ],
];

/** Presses the button, kills once at the moment given, and returns when a
 * desktop runs again, with whether it was killed. The user opens Farol where
 * nothing else does. */
async function restart(window, [what, seen] = []) {
  const before = mac.desktop();
  let killed = false;
  await window.press("AXButton", "Install and Relaunch");
  if (seen) {
    await until(what, 300, seen, 20);
    const app = mac.desktop();
    // Only the desktop that was asked to restart: a new one is not to be killed.
    if (app?.pid === before.pid) {
      kill(app);
      killed = true;
    } else say("NOT KILLED: the desktop had already ended");
  }
  let after = await watchRestart(window, before, seen ? 120 : 900);
  if (!after && seen) {
    say("nothing opened Farol after the kill, so the user opens it");
    mac.open();
    after = await watchRestart(window, before);
  }
  if (!after) throw new Error("NO_NEW_DESKTOP");
  return killed;
}

/** A killed restart leaves one whole version. While it is the old one, the user
 * goes on with what the window offers. */
async function restartKilled(context, from, to) {
  const { window, work } = context;
  const killed = [];
  for (const moment of [...restartKills, undefined]) {
    if (await restart(window, moment)) killed.push(moment[0]);
    if (mac.installedVersion().startsWith(`${to} `)) {
      if (!killed.length) throw new Error("NO_KILL_IN_THE_RESTART");
      say(`killed in the restart when: ${killed.join("; ")}`);
      return;
    }
    await runs(window, from);
    mac.sayRecords();
    await openUpdates(window);
    try {
      await until("the window offers a way on", 90, () => {
        const tree = window.tree();
        return ["Install and Relaunch", "Download Update"].some((name) =>
          tree.includes(name),
        );
      });
    } finally {
      window.sayTree(`after the kill: ${moment?.[0]}`);
      context.heard = mac.sayRequests(work, context.heard);
    }
    if (window.tree().includes("Download Update")) await download(window);
  }
  throw new Error("STILL_THE_OLD_VERSION");
}

/** Removes Farol from the disposable machine and installs one version anew. */
async function installAnew(window, version) {
  for (const process_ of mac.farolProcesses())
    try {
      process.kill(process_.pid, "SIGKILL");
    } catch {
      // It has ended.
    }
  await until("nothing of Farol runs", 30, () => !mac.farolProcesses().length);
  mac.removeFarol();
  say(`installing ${version} with its own installer from the local GitHub`);
  const installer = path.join(process.cwd(), "scripts/install-release.sh");
  await install(window, installer, version);
}

/** A: 0.5.34 to a new package. B: that one to the next. C: the same to a third
 * with a kill in the download and one in the restart. */
async function updates() {
  const folder = path.resolve(process.argv[3]);
  const versions = fs
    .readdirSync(folder)
    .sort((left, right) => left.localeCompare(right, "en", { numeric: true }));
  if (versions.length !== 3)
    throw new Error(`THREE_PACKAGES_REQUIRED: ${versions.length}`);
  const context = await prepare();
  const { work, window, releases } = context;
  // Every release can be downloaded; the list names it when its turn comes.
  for (const version of versions)
    releases.push(
      mac.releaseOf(
        `v${version}`,
        path.join(folder, version),
        false,
        `The journey of a real update, ${version}.`,
      ),
    );
  mac.publish(work, { releases });
  mac.sessionVariable("NODE_EXTRA_CA_CERTS", path.join(work, "ca.pem"));
  mac.open();
  let now = OLD.tag.slice(1);
  const failed = [];
  for (const [index, next] of versions.entries()) {
    const name = "ABC"[index];
    say(`==== ${name}: ${now} to ${next}${name === "C" ? ", with kills" : ""}`);
    try {
      if (name !== "A" && failed.length) {
        // A copy that is new here looks for its own release in the list.
        releases.find(({ tag }) => tag === `v${now}`).listed = true;
        mac.publish(work, { releases });
        await installAnew(window, now);
        mac.open();
      }
      await runs(window, now);
      releases.find(({ tag }) => tag === `v${next}`).listed = true;
      mac.publish(work, { releases });
      await update(context, now, next, { killRestart: name === "C" });
      say(`==== ${name} PASSED`);
    } catch (error) {
      failed.push(name);
      say(`==== ${name} FAILED: ${error.message}`);
      // Quiet first: the pages may still be building what is read of them.
      await mac.pause(10_000);
      tell(window);
      context.heard = mac.sayRequests(work, context.heard);
    }
    now = next;
  }
  if (failed.length) throw new Error(`failed: ${failed.join(", ")}`);
}

/** Everything there is to read after a failure. */
function tell(window) {
  for (const read of [
    () => window?.sayTree("at the failure"),
    mac.sayProcesses,
    mac.sayInstalled,
    mac.sayRecords,
    mac.sayCrashes,
  ])
    try {
      read();
    } catch (error) {
      say(`not read: ${error.message}`);
    }
}

const journeys = { probe, update: updates };
const journey = journeys[process.argv[2]];
if (!journey) throw new Error("USAGE: journey.mjs probe | update <packages>");
mac.requireDisposableMac();
try {
  await journey();
  say("JOURNEY ENDED: everything it looks for was seen");
} catch (error) {
  say(`JOURNEY FAILED: ${error.message}`);
  if (process.argv[2] === "probe") tell();
  process.exitCode = 1;
}
// The server is another user's process and must not hold the step open.
process.exit();
