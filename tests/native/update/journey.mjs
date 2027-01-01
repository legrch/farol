import { spawn, spawnSync } from "node:child_process";
import { generateKeyPairSync } from "node:crypto";
import {
  existsSync,
  readFileSync,
  writeFileSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  rmSync,
  openSync,
  closeSync,
  realpathSync,
} from "node:fs";
import { createServer } from "node:http";
import { homedir, constants } from "node:os";
import { join, isAbsolute } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { OWNER_FILE, writeOwner } from "../../../tooling/owned-scratch.mjs";
import { LAUNCHER, RUNTIME } from "../../../tooling/signing-policy.mjs";
import {
  bundleId,
  cases,
  desktopCases,
  identifier,
  offer,
  immediate,
  installing,
  stagedCases,
  verdict,
} from "./cases.mjs";
import { repo, run, build, pack, verify, version } from "./bundle.mjs";

const framework = process.argv[2]?.match(/^--framework=(.+)$/u)?.[1];
if (
  process.platform !== "darwin" ||
  !framework ||
  !isAbsolute(framework) ||
  process.argv.length !== 3
)
  throw new Error(
    "On macOS run node tests/native/update/journey.mjs --framework=/absolute/patched",
  );
const deadline = Date.now() + 280000;
const cancellation = new AbortController();
const { signal } = cancellation;
const sessions = [];
const library = join(homedir(), "Library");
const caches = join(library, "Caches");
let root;
let ownsProfile = false;

function stop() {
  cancellation.abort(new Error("Journey interrupted"));
}
process.on("SIGINT", stop);
process.on("SIGTERM", stop);
const watchdog = setTimeout(stop, deadline - Date.now());

function checkTime() {
  signal.throwIfAborted();
  if (Date.now() > deadline) throw new Error("Journey deadline reached");
}
async function waitFor(description, timeout, predicate) {
  const end = Date.now() + timeout;
  do {
    checkTime();
    if (predicate()) return;
    await sleep(100, undefined, { signal });
  } while (Date.now() < end);
  throw new Error("Timed out waiting for " + description);
}

function processes(dir) {
  const rows = run("/bin/ps", "-axww", "-o", "pid=,comm=");
  const owned = [];
  for (const line of rows.split("\n")) {
    const match = /^\s*(\d+)\s+(.+)$/u.exec(line);
    if (!match || !match[2].startsWith(dir + "/")) continue;
    owned.push({ pid: Number(match[1]), path: match[2] });
  }
  return owned;
}

function cleanProfile() {
  for (const entry of readdirSync(caches)) {
    if (entry.startsWith(identifier))
      rmSync(join(caches, entry), { force: true, recursive: true });
  }
  spawnSync("defaults", ["delete", bundleId("savedfeed")], {
    stdio: "ignore",
    timeout: 5000,
  });
  const preferences = join(library, "Preferences");
  for (const entry of readdirSync(preferences)) {
    if (entry.startsWith(identifier + "."))
      rmSync(join(preferences, entry), { force: true });
  }
}

function read(file) {
  return existsSync(file) ? readFileSync(file, "utf8") : "";
}
function diagnostics(session) {
  return read(join(session.dir, "diagnostics"))
    .split("\n")
    .filter((line) => line.includes("desktop_launcher_update_failed"))
    .join("\n");
}

async function prepare(name, privateKey, publicEdKey) {
  checkTime();
  const dir = join(root, name);
  mkdirSync(dir);
  const server = createServer((request, response) => {
    const url = request.url.split("?")[0];
    response.setHeader("Cache-Control", "no-store");
    if (url === "/appcast.xml") {
      session.feed = true;
      session.fetched = Date.now();
      response.setHeader("Content-Type", "application/rss+xml");
      response.end(session.data.feed);
    } else if (url === "/Farol.zip") {
      session.requested = true;
      response.writeHead(200, {
        "Content-Type": "application/zip",
        "Content-Length": session.data.archive.length,
      });
      response.end(session.data.archive);
    } else response.writeHead(404).end();
  });
  const session = {
    name,
    dir,
    server,
    app: join(dir, "Farol.app"),
    feed: false,
    requested: false,
    staged: false,
  };
  sessions.push(session);
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  session.base = "http://127.0.0.1:" + server.address().port;
  const bytes = pack(
    root,
    dir,
    session.base + "/appcast.xml",
    publicEdKey,
    bundleId(name),
  );
  session.data = offer(name, session.base, bytes, privateKey);
}

function launch(session) {
  // A feed saved by another build must not win over the packaged one.
  if (session.name === "savedfeed")
    run(
      "defaults",
      "write",
      bundleId(session.name),
      "SUFeedURL",
      "http://127.0.0.1:9/other.xml",
    );
  const fd = openSync(join(session.dir, "diagnostics"), "w");
  try {
    const child = spawn(join(session.app, LAUNCHER), [], {
      cwd: session.dir,
      stdio: ["ignore", fd, fd],
      detached: true,
    });
    session.child = child;
    child.once("error", (error) => {
      session.error = error;
    });
    child.once("exit", (code, signal) => {
      session.exit = { code, signal, at: Date.now() };
    });
  } finally {
    closeSync(fd);
  }
}

function ready(session) {
  const { name } = session;
  const errors = diagnostics(session);
  if (session.error || session.exit)
    throw session.error ?? new Error("Launcher exited before the order");
  if (immediate.has(name)) return true;
  if (name === "lower")
    return session.feed && Date.now() - session.fetched >= 6000;
  if (name === "offline" || name === "unsignedfeed") return Boolean(errors);
  if (errors) return true;
  if (!session.requested || !stagedCases.has(name)) return false;
  const probe = spawnSync(join(root, "status"), [bundleId(name)], {
    timeout: 3000,
  });
  if (probe.error && probe.error.code !== "ETIMEDOUT") throw probe.error;
  if (probe.status === 0) session.staged = true;
  return session.staged;
}

function terminate(session) {
  const { name, child, dir } = session;
  if (name === "killed") child.kill("SIGKILL");
  else if (name === "logout" || name === "logoutplain")
    run(join(root, "quit"), String(child.pid));
  else writeFileSync(join(dir, "order"), name);
}

async function exercise(session) {
  const { name, dir, app } = session;
  const events = join(dir, "events");
  const failures = [];
  if (name === "ask") writeFileSync(join(dir, "ask"), "check");
  const started = Date.now();
  launch(session);
  try {
    await waitFor("Electron startup", 10000, () => {
      if (session.error || session.exit)
        throw session.error ?? new Error("Launcher exited before Electron");
      return read(events).includes("start 1.0.0 ");
    });
    await waitFor(
      "check or staged installer",
      name === "ask" ? 35000 : 170000,
      () =>
        ready(session) &&
        (!desktopCases.includes(name) ||
          read(events).includes("ready 1.0.1\n")),
    );
    // Let AppKit finish dispatching the ready callback or enter its run loop.
    await sleep(500, undefined, { signal });
    if (version(app) !== "1.0.0/100")
      failures.push("app replaced before desktop exit");
    const ordered = Date.now();
    terminate(session);
    await waitFor(
      "launcher termination",
      name.startsWith("logout") || name === "early" ? 10000 : 35000,
      () => session.exit,
    );
    session.elapsed = session.exit.at - ordered;
  } catch (error) {
    failures.push(error.message);
    session.child.kill("SIGKILL");
  }
  const installs = installing.has(name);
  const ended = session.exit?.at ?? Date.now();
  const remaining = () =>
    Math.max(0, ended + (installs ? 30000 : 15000) - Date.now());
  if (installs) {
    await waitFor(
      "build 101",
      remaining(),
      () => version(app) === "1.0.1/101",
    ).catch((error) => failures.push(error.message));
  } else await sleep(remaining(), undefined, { signal });
  const duration = Date.now() - started;
  if (name === "restart") {
    await waitFor(
      "one relaunch and exit",
      remaining(),
      () =>
        read(events).includes("start 1.0.1 ") && processes(dir).length === 0,
    ).catch((error) => failures.push(error.message));
  }
  // An unwanted start can follow the swap a little later.
  if (installs) await sleep(5000, undefined, { signal });
  const log = read(events);
  const evidence = {
    ...session.exit,
    duration,
    asked: log.includes("asked\n"),
    ready: log.includes("ready 1.0.1\n"),
    restart: log.includes("restart\n"),
    elapsed: session.elapsed,
    starts: [...log.matchAll(/^start (\S+)/gmu)].map((match) => match[1]),
    eof: log.includes("eof\n"),
    forwarded: log.includes("signal " + constants.signals.SIGTERM + "\n"),
    frame: log.match(/^drained (true|false)$/mu)?.[1] ?? null,
    running: processes(dir).map((p) => p.pid),
    staged: session.staged,
    feed: session.feed,
    archive: session.requested,
    errors: diagnostics(session),
    version: version(app),
    verified: false,
  };
  try {
    verify(app);
    if (version(join(app, RUNTIME)) !== evidence.version)
      failures.push("Electron bundle version mismatch");
    evidence.verified = true;
  } catch (error) {
    failures.push(error.message);
  }
  failures.push(...verdict(name, evidence));
  console.log(
    name,
    failures.length ? "FAIL" : "PASS",
    JSON.stringify({ ...evidence, events: log.trim(), failures }),
  );
  if (failures.length) process.exitCode = 1;
}

async function cleanup() {
  for (const { server, child } of sessions) {
    server.close();
    server.closeAllConnections();
    child?.kill("SIGKILL");
  }
  try {
    if (ownsProfile) {
      // Detached helpers and a possible LaunchServices relaunch have their own
      // process groups. Restrict every signal to an executable inside this run.
      for (let attempt = 0; attempt < 10; attempt++) {
        const live = processes(root);
        if (!live.length) break;
        for (const { pid } of live) {
          try {
            process.kill(pid, "SIGKILL");
          } catch (error) {
            if (error.code !== "ESRCH") throw error;
          }
        }
        await sleep(200);
      }
      if (processes(root).length)
        throw new Error("Test processes survived cleanup");
    }
  } finally {
    try {
      if (ownsProfile) cleanProfile();
    } finally {
      if (root) rmSync(root, { force: true, recursive: true });
    }
  }
}

async function main() {
  const parent = join(repo, "_output/tmp");
  mkdirSync(parent, { recursive: true });
  root = realpathSync(mkdtempSync(join(parent, "update-journey-")));
  await writeOwner(root);
  if (!existsSync(join(root, OWNER_FILE)))
    throw new Error(
      "Cannot record scratch owner: /bin/ps -o pgid=,lstart= -p " + process.pid,
    );
  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const publicEdKey = Buffer.from(
    publicKey.export({ format: "jwk" }).x,
    "base64url",
  ).toString("base64");
  await build(root, framework, publicEdKey);
  // The identifier is reserved for this manual test. Avoid concurrent runs.
  const lock = join(parent, "update-journey.lock");
  mkdirSync(lock);
  try {
    await writeOwner(lock);
    ownsProfile = true;
    cleanProfile();
    for (const name of cases) await prepare(name, privateKey, publicEdKey);
    // Reserve the offline port until all other listeners have bound.
    await new Promise((resolve) =>
      sessions.find((s) => s.name === "offline").server.close(resolve),
    );
    await Promise.all(
      sessions.map(async (session) => {
        try {
          await exercise(session);
        } catch (error) {
          console.error(
            session.name,
            "FAIL",
            error.message,
            diagnostics(session),
          );
          process.exitCode = 1;
        }
      }),
    );
  } finally {
    try {
      await cleanup();
    } finally {
      rmSync(lock, { recursive: true, force: true });
    }
  }
}

try {
  await main();
} finally {
  clearTimeout(watchdog);
  if (!ownsProfile) await cleanup();
}
