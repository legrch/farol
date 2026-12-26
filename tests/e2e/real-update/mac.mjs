// The disposable hosted Mac of the journey: its GitHub, its trust, its Farol
// and what can be read of them. Every function here changes or reads that
// machine, so nothing starts on any other.
import { execFileSync, spawn } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { treeDigest } from "../../../tooling/artifact-digest.mjs";
import { HOSTS, recordedHeaders } from "./github.mjs";

export const APP = "/Applications/Farol.app";
const here = path.dirname(fileURLToPath(import.meta.url));
const home = os.homedir();
const profile = path.join(
  home,
  "Library/Application Support/io.github.legrch.farol",
);
export const updates = path.join(profile, "installed-updates");

export function requireDisposableMac(
  env = process.env,
  platform = process.platform,
) {
  if (
    platform !== "darwin" ||
    env.GITHUB_ACTIONS !== "true" ||
    env.RUNNER_ENVIRONMENT !== "github-hosted"
  )
    throw new Error("DISPOSABLE_HOSTED_MAC_REQUIRED");
}

const started = Date.now();
export const say = (text) =>
  fs.writeSync(
    1,
    `[${((Date.now() - started) / 1000).toFixed(1).padStart(7)} s] ${text}\n`,
  );
export const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export function run(command, args, options = {}) {
  return execFileSync(command, args, {
    encoding: "utf8",
    maxBuffer: 64 * 1024 * 1024,
    ...options,
  });
}

function attempt(command, args) {
  try {
    return { ok: true, text: run(command, args, { stdio: "pipe" }).trim() };
  } catch (error) {
    return {
      ok: false,
      text: `${error.stdout ?? ""}${error.stderr ?? ""}`.trim(),
    };
  }
}

export async function until(what, seconds, look, everyMs = 1000) {
  const from = Date.now();
  for (;;) {
    const found = await look();
    if (found) {
      say(`${what}: after ${((Date.now() - from) / 1000).toFixed(1)} s`);
      return found;
    }
    if (Date.now() - from > seconds * 1000) throw new Error(`TIMEOUT: ${what}`);
    await pause(everyMs);
  }
}

export function sha256(file) {
  const digest = createHash("sha256");
  const descriptor = fs.openSync(file, "r");
  const buffer = Buffer.alloc(1 << 20);
  for (let size; (size = fs.readSync(descriptor, buffer)) > 0;)
    digest.update(buffer.subarray(0, size));
  fs.closeSync(descriptor);
  return digest.digest("hex");
}

/** A release's three files, as github.mjs lists and serves them. */
export function releaseOf(tag, folder, listed, notes) {
  const files = fs
    .readdirSync(folder, { withFileTypes: true })
    // The producer also leaves a folder of private evidence there.
    .filter((entry) => entry.isFile())
    .map(({ name }) => name)
    .sort()
    .map((name) => {
      const file = path.join(folder, name);
      return {
        name,
        path: file,
        size: fs.statSync(file).size,
        sha256: sha256(file),
      };
    });
  return { tag, listed, ...(notes ? { notes } : {}), files };
}

/** The answers of the real GitHub, read before this machine takes its names. */
export function recordGithub(work, tag) {
  const curl = (name, url, more = [], config = "") => {
    const headers = path.join(work, `${name}.headers`);
    const body = path.join(work, `${name}.body`);
    run(
      "/usr/bin/curl",
      [
        ...["--fail", "--silent", "--show-error", "--http1.1"],
        ...["--config", "-", "--dump-header", headers, "--output", body],
        ...[...more, url],
      ],
      { input: config },
    );
    return { headers: fs.readFileSync(headers, "utf8"), body };
  };
  const token = process.env.GITHUB_TOKEN;
  const api = curl(
    "api",
    "https://api.github.com/repos/legrch/farol/releases?per_page=100",
    ["--header", "Accept: application/vnd.github+json"],
    // The runner shares its address, so an anonymous read can be over the limit.
    // The token goes by the standard input: a failed command is printed whole.
    token ? `header = "Authorization: Bearer ${token}"\n` : "",
  );
  const manifest = `https://github.com/legrch/farol/releases/download/${tag}/farol-release.json`;
  const site = curl("site", manifest);
  const asset = curl("asset", manifest, ["--location"]);
  const recorded = {
    list: JSON.parse(fs.readFileSync(api.body, "utf8")),
    api: recordedHeaders(api.headers),
    site: recordedHeaders(site.headers),
    asset: recordedHeaders(asset.headers),
  };
  fs.writeFileSync(path.join(work, "recorded.json"), JSON.stringify(recorded));
  say(`recorded GitHub: ${recorded.list.length} releases`);
}

/** Downloads a public release with the pinned archive digest. */
export function downloadRelease(tag, folder, archiveSha256) {
  fs.mkdirSync(folder, { recursive: true });
  const archive = `Farol-${tag.slice(1)}-darwin-arm64.zip`;
  for (const name of [archive, "farol-release.json", "SHA256SUMS"])
    run("/usr/bin/curl", [
      ...["--fail", "--silent", "--show-error", "--location"],
      ...["--output", path.join(folder, name)],
      `https://github.com/legrch/farol/releases/download/${tag}/${name}`,
    ]);
  const found = sha256(path.join(folder, archive));
  if (found !== archiveSha256) throw new Error(`ARCHIVE_DIGEST: ${found}`);
  say(`downloaded ${archive}, SHA-256 ${found} as pinned`);
}

/** An authority of this job, trusted by this machine as a user trusts one. */
export function trustOwnAuthority(work) {
  const openssl = (...args) =>
    run("/usr/bin/openssl", args, { cwd: work, stdio: "pipe" });
  fs.writeFileSync(
    path.join(work, "leaf.ext"),
    [
      `subjectAltName=${HOSTS.map((host) => `DNS:${host}`).join(",")}`,
      "basicConstraints=CA:FALSE",
      "keyUsage=digitalSignature,keyEncipherment",
      "extendedKeyUsage=serverAuth",
    ].join("\n"),
  );
  fs.writeFileSync(
    path.join(work, "ca.cnf"),
    "[req]\ndistinguished_name=dn\nx509_extensions=ca\nprompt=no\n[dn]\nCN=Farol update journey\n[ca]\nbasicConstraints=critical,CA:TRUE\nkeyUsage=critical,keyCertSign,cRLSign\nsubjectKeyIdentifier=hash\n",
  );
  openssl(
    ...["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "30"],
    ...["-config", "ca.cnf", "-keyout", "ca.key", "-out", "ca.pem"],
  );
  openssl(
    ...["req", "-newkey", "rsa:2048", "-nodes", "-subj", `/CN=${HOSTS[0]}`],
    ...["-keyout", "key.pem", "-out", "leaf.csr"],
  );
  openssl(
    ...["x509", "-req", "-in", "leaf.csr", "-CA", "ca.pem", "-CAkey", "ca.key"],
    ...["-CAcreateserial", "-days", "30", "-sha256"],
    ...["-extfile", "leaf.ext", "-out", "cert.pem"],
  );
  run("/usr/bin/sudo", [
    ...["/usr/bin/security", "add-trusted-cert", "-d", "-r", "trustRoot"],
    ...["-k", "/Library/Keychains/System.keychain", path.join(work, "ca.pem")],
  ]);
  say("this machine trusts the authority of this job (system keychain)");
}

/** The server reads this file for every request, so it is replaced whole. */
export function publish(work, state) {
  const file = path.join(work, "state.json");
  fs.writeFileSync(`${file}.new`, JSON.stringify(state));
  fs.renameSync(`${file}.new`, file);
}

const serverLog = (work) => path.join(work, "server.log");

/** From here on the three hosts of GitHub are this machine. */
export async function becomeGithub(work) {
  run("/usr/bin/sudo", ["/usr/bin/tee", "-a", "/etc/hosts"], {
    input: `${HOSTS.map((host) => `127.0.0.1 ${host}`).join("\n")}\n`,
    stdio: ["pipe", "ignore", "inherit"],
  });
  run("/usr/bin/sudo", ["/usr/bin/dscacheutil", "-flushcache"]);
  attempt("/usr/bin/sudo", ["/usr/bin/killall", "-HUP", "mDNSResponder"]);
  const log = fs.openSync(serverLog(work), "a");
  spawn(
    "/usr/bin/sudo",
    [process.execPath, path.join(here, "server.mjs"), work],
    { stdio: ["ignore", log, log], detached: true },
  ).unref();
  await until("the local GitHub listens", 20, () =>
    requests(work).some((event) => event.event === "listening"),
  );
  // The system's own client, with the system's own trust.
  const seen = attempt("/usr/bin/curl", [
    ...["--silent", "--show-error", "--output", "/dev/null"],
    ...["--write-out", "%{http_code} %{remote_ip}"],
    "https://api.github.com/repos/legrch/farol/releases?per_page=100",
  ]);
  say(`curl through the changed names: ${seen.text}`);
}

export function requests(work) {
  if (!fs.existsSync(serverLog(work))) return [];
  return fs
    .readFileSync(serverLog(work), "utf8")
    .split("\n")
    .filter(Boolean)
    .map((line) => {
      try {
        return JSON.parse(line);
      } catch {
        return { event: "text", line };
      }
    });
}

/** Prints what the local GitHub heard since `from`, and returns how much. */
export function sayRequests(work, from) {
  const all = requests(work);
  for (const event of all.slice(from)) say(`  github ${JSON.stringify(event)}`);
  return all.length;
}

// ---- the application ----

/** The environment of a user's session: nothing of the job reaches the app. */
export const session = () => ({
  HOME: home,
  USER: os.userInfo().username,
  LOGNAME: os.userInfo().username,
  PATH: "/usr/bin:/bin:/usr/sbin:/sbin",
  TMPDIR: process.env.TMPDIR ?? "/tmp",
  LANG: "en_US.UTF-8",
});

/** launchd gives the variable to every app that is opened later. */
export function sessionVariable(name, value) {
  run("/bin/launchctl", value ? ["setenv", name, value] : ["unsetenv", name]);
}

export function open(extra = {}) {
  run("/usr/bin/open", ["-a", APP], { env: { ...session(), ...extra } });
  say(`opened ${APP}`);
}

export function processes() {
  return run("/bin/ps", ["-axww", "-o", "pid=,ppid=,lstart=,command="])
    .split("\n")
    .map((line) =>
      /^\s*(\d+)\s+(\d+)\s+(\w+ +\w+ +\d+ [\d:]+ \d+)\s+(.*)$/u.exec(line),
    )
    .filter(Boolean)
    .map(([, pid, parent, start, command]) => ({
      pid: Number(pid),
      parent: Number(parent),
      start,
      command: command.trim(),
    }));
}

const isLauncher = ({ command }) => command.includes("run-desktop-launcher");

/** The desktop itself: the child of the installed launcher. It names itself
 * "Farol", so its own command line does not tell its place. */
export function desktopIn(all) {
  for (const launcher of all.filter(isLauncher)) {
    const app = all.find(({ parent }) => parent === launcher.pid);
    if (app) return { ...app, launcher: launcher.command };
  }
  return undefined;
}

export const desktop = () => desktopIn(processes());

export function farolIn(all) {
  const app = desktopIn(all);
  return all.filter(
    ({ pid, command }) =>
      pid === app?.pid ||
      command === "Farol" ||
      command.includes("/Farol.app/") ||
      command.includes("/installed-updates/") ||
      /(?:^|\/)farol-backend(?: |$)/u.test(command),
  );
}

export const farolProcesses = () => farolIn(processes());

export function sayProcesses() {
  const found = farolProcesses();
  say(`Farol processes: ${found.length}`);
  for (const { pid, parent, start, command } of found)
    say(`  ${pid} < ${parent} | ${start} | ${command.slice(0, 220)}`);
}

export const buildWindowTool = (work) => {
  const tool = path.join(work, "window");
  run("/usr/bin/xcrun", [
    "swiftc",
    "-o",
    tool,
    path.join(here, "window.swift"),
  ]);
  return tool;
};

/** The window of updates whole, and of any other what it says of an update. */
export function aboutUpdates(tree) {
  let whole = false;
  const all = tree.split("\n");
  const kept = all.filter((line) => {
    if (line.startsWith("AXWindow\t")) {
      whole = line.endsWith("\tFarol Updates");
      return true;
    }
    return whole || /updat|recover|version|relaunch|^windows/iu.test(line);
  });
  return [...kept, `(${all.length - kept.length} other lines)`];
}

export function windowTool(tool) {
  // A page needs quiet to build its tree, so a process is asked once, and again
  // only when no page of it could be read for a long time.
  let asked = { pid: 0, at: 0 };
  const tree = () => {
    const app = desktop();
    if (!app) return "";
    const read = attempt(tool, ["tree", String(app.pid)]).text;
    const late = !read.includes("AXWebArea") && Date.now() - asked.at > 20_000;
    if (read.includes("AXWindow") && (asked.pid !== app.pid || late)) {
      say(`  accessibility: ${attempt(tool, ["ask", String(app.pid)]).text}`);
      asked = { pid: app.pid, at: Date.now() };
    }
    return read;
  };
  const act = (...args) => {
    const app = desktop();
    if (!app) return { ok: false, text: "NOT_RUNNING" };
    const [action, ...rest] = args;
    return attempt(tool, [action, String(app.pid), ...rest]);
  };
  return {
    trusted: () => attempt(tool, ["trusted"]).text,
    tree,
    sayTree(what) {
      say(`window: ${what}`);
      for (const line of aboutUpdates(tree())) say(`  ${line}`);
    },
    async press(role, name, seconds = 30) {
      let last;
      await until(`pressed "${name}"`, seconds, () => {
        last = act("press", role, name);
        return last.ok;
      }).catch((error) => {
        throw new Error(`${error.message} (${last?.text})`);
      });
    },
    async menu(name, seconds = 30) {
      let last;
      await until(`chose menu "${name}"`, seconds, () => {
        last = act("menu", name);
        return last.ok;
      }).catch((error) => {
        throw new Error(`${error.message} (${last?.text})`);
      });
    },
    shows: (seconds, text) =>
      until(`the window says "${text}"`, seconds, () => tree().includes(text)),
  };
}

export function installedVersion(app = APP) {
  const read = (key) =>
    attempt("/usr/libexec/PlistBuddy", [
      "-c",
      `Print :${key}`,
      path.join(app, "Contents/Info.plist"),
    ]).text;
  return `${read("CFBundleShortVersionString")} (${read("CFBundleVersion")})`;
}

export function sayInstalled() {
  say(`installed: ${installedVersion()}`);
  say(`  attributes: ${attempt("/usr/bin/xattr", [APP]).text || "none"}`);
  const signed = attempt("/usr/bin/codesign", ["--display", APP]).text;
  say(`  outer signature: ${signed.replaceAll("\n", " ")}`);
  const slot = path.dirname(APP);
  say(
    `  ${slot}: ${fs
      .readdirSync(slot)
      .filter((name) => name.toLowerCase().includes("farol"))
      .join(", ")}`,
  );
}

/** What a read gives, or `gone` where Farol removed the entry meanwhile. */
function unlessGone(read, gone) {
  try {
    return read();
  } catch (error) {
    if (error.code === "ENOENT") return gone;
    throw error;
  }
}

/** Names three levels deep, and the small records whole. */
export function sayRecords() {
  if (!fs.existsSync(updates)) return say("records: none");
  say("records:");
  const visit = (folder, depth) => {
    const entries = unlessGone(
      () => fs.readdirSync(folder, { withFileTypes: true }),
      [],
    );
    for (const entry of entries) {
      const file = path.join(folder, entry.name);
      const name = path.relative(updates, file);
      if (entry.isDirectory()) {
        say(
          `  ${name}/${entry.name.endsWith(".app") ? ` ${installedVersion(file)}` : ""}`,
        );
        if (depth < 3 && !entry.name.endsWith(".app")) visit(file, depth + 1);
        continue;
      }
      const line = unlessGone(() => {
        const { size } = fs.lstatSync(file);
        const text =
          /\.json(?:l)?$/u.test(name) && size <= 8192
            ? ` ${fs.readFileSync(file, "utf8").trim().replaceAll("\n", " ⏎ ")}`
            : "";
        return `${size} B${text}`;
      }, "went away meanwhile");
      say(`  ${name} ${line}`);
    }
  };
  visit(updates, 1);
}

/** The end of the log of operations, which holds no content of the work. */
export function sayOperations() {
  const folder = path.join(profile, "farol-state/operations");
  const names = unlessGone(() => fs.readdirSync(folder), []);
  if (!names.length) return say("operations: none");
  for (const name of names) {
    const file = path.join(folder, name);
    const text = unlessGone(
      () => (fs.lstatSync(file).isFile() ? fs.readFileSync(file, "utf8") : ""),
      "",
    );
    say(`operations: ${name}`);
    for (const line of text.trim().split("\n").slice(-25))
      say(`  ${line.slice(0, 600)}`);
  }
}

/** Every archive that Farol keeps or is writing, by its path, with its size.
 * Each search has a download folder of its own. */
export function archivesOnDisk(folder = updates) {
  const list = (...names) =>
    unlessGone(() => fs.readdirSync(path.join(folder, ...names)), []);
  return Object.fromEntries(
    list()
      // `download-pending.json` lies beside the folders.
      .filter((name) => /^download-[^.]+$/u.test(name))
      .flatMap((name) =>
        list(name, "github-updates").map(
          (archive) => `${name}/github-updates/${archive}`,
        ),
      )
      .map((name) => [
        name,
        fs.statSync(path.join(folder, name), { throwIfNoEntry: false })?.size,
      ])
      .filter(([, size]) => size !== undefined),
  );
}

/** Every application that is still below the folder of updates, by its path. */
export function applicationsLeft(folder = updates) {
  const left = [];
  const visit = (name) => {
    const entries = unlessGone(
      () => fs.readdirSync(path.join(folder, name), { withFileTypes: true }),
      [],
    );
    for (const entry of entries) {
      if (!entry.isDirectory()) continue;
      const below = path.join(name, entry.name);
      // An image that is being removed has a name of its own.
      if (/\.app$|^\.spent-/u.test(entry.name)) left.push(below);
      else visit(below);
    }
  };
  visit("");
  return left.sort();
}

/** Why the images below the folder of updates are not the one image of the
 * running build, a real folder that holds that build; null when they are. */
export async function imageLeft(
  digest,
  folder = updates,
  measure = treeDigest,
) {
  const left = applicationsLeft(folder);
  const own = `installed-execution/${digest}/Farol.app`;
  if (left.length !== 1 || left[0] !== own)
    return `left: ${left.join(", ") || "none"}`;
  // applicationsLeft follows no link: this is a folder.
  const found = await measure(path.join(folder, own));
  return found === digest ? null : `${own} holds ${found}`;
}

export function readRecord(name) {
  try {
    return JSON.parse(fs.readFileSync(path.join(updates, name), "utf8"));
  } catch {
    return null;
  }
}

/** What the helper of one operation has written so far. */
export function helperLog(operationId) {
  const file = path.join(updates, operationId, "helper.log.jsonl");
  return fs.existsSync(file) ? fs.readFileSync(file, "utf8") : "";
}

/** Only this disposable machine's own copy and profile, both made by the job. */
export function removeFarol() {
  requireDisposableMac();
  const slot = path.dirname(APP);
  for (const name of fs.readdirSync(slot))
    if (name.startsWith("Farol.app"))
      fs.rmSync(path.join(slot, name), { recursive: true });
  fs.rmSync(profile, { recursive: true, force: true });
  fs.rmSync(`${profile}-installer`, { recursive: true, force: true });
}

/** What macOS wrote about programs that ended by a fault. */
export function sayCrashes() {
  const folder = path.join(home, "Library/Logs/DiagnosticReports");
  const names = fs.existsSync(folder) ? fs.readdirSync(folder) : [];
  say(`crash reports: ${names.join(", ") || "none"}`);
}

/** Quit from the menu, as a user does, and nothing of Farol is left. */
export async function quit(window) {
  await window.menu("Quit Farol");
  await until("Farol has quit", 120, () => farolProcesses().length === 0);
}
