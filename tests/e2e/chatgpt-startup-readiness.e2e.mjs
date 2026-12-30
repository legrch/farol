import { setTimeout as delay } from "node:timers/promises";
import { settleFixtureCleanup } from "../support/fixture-cleanup.mjs";
import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { createRequire } from "node:module";
import { buildSync } from "esbuild";
import { OWNER_FILE, writeOwner } from "../../tooling/owned-scratch.mjs";
import { observeProcesses } from "../../tooling/output-retention.mjs";
import { cancellable, displayEnvironment } from "../support/electron.mjs";

// Real hidden Electron with a loopback DOM and deliberately unfinished image.
// Observe sign-in across a document change without contacting a provider.
const root = path.resolve(import.meta.dirname, "../..");
const arguments_ = process.argv.slice(2);
const cleanupFailureFixture =
  arguments_.length === 1 && arguments_[0] === "--cleanup-failure-fixture";
assert.ok(
  arguments_.length === 0 || cleanupFailureFixture,
  "Unknown fixture selection",
);
const cancellation = cancellable();
const scratchParent = path.join(root, "_output", "tmp");
await fs.mkdir(scratchParent, { recursive: true });
const scratch = await fs.mkdtemp(
  path.join(scratchParent, "chatgpt-readiness-native-"),
);
const entry = path.join(scratch, "fixture.mjs");
let issued = false,
  terminalObserved = false,
  injectedFailure = false,
  scratchRemoved = false;
const syntheticPage = `<!doctype html><html><body>
<textarea id="prompt-textarea"></textarea>
</body></html>`;

try {
  await writeOwner(scratch);
  await fs.access(path.join(scratch, OWNER_FILE));
  buildSync({
    stdin: {
      contents: `
import assert from 'node:assert/strict';
import { writeSync } from 'node:fs';
import http from 'node:http';
import { app, BrowserWindow } from 'electron';
import { ChatGptRoute } from './apps/desktop/chatgpt/route.ts';
import { keepDictionaryLocal } from './tests/support/electron.mjs';
keepDictionaryLocal(app);
app.setPath('userData', ${JSON.stringify(path.join(scratch, "profile"))});
// The Dock exists only on macOS.
app.dock?.hide();
let route;
const held = new Set();
let acknowledgeHeld;
const heldArrived = new Promise(resolve => { acknowledgeHeld = resolve; });
let nonGetRequests = 0;
let acknowledgeRetained, releaseRetained;
const retainedRequested = new Promise(resolve => { acknowledgeRetained = resolve; });
const page = ${JSON.stringify(syntheticPage)};
const hydratingPage = page.replace('</body>', '<button id="session-hydration">Log in</button><img src="/held.svg"></body>');
const server = http.createServer((req, res) => {
  if (req.method !== 'GET') nonGetRequests++;
  const url = new URL(req.url, 'http://127.0.0.1');
  if (url.pathname === '/held.svg') {
    held.add(res);
    acknowledgeHeld();
    res.once('close', () => held.delete(res));
    return;
  }
  if (url.pathname !== '/') { res.writeHead(404).end(); return; }
  res.writeHead(200, { 'content-type': 'text/html' });
  if (url.searchParams.get('retained-load') === 'true') {
    releaseRetained=()=>res.end(hydratingPage);
    acknowledgeRetained();
  } else res.end(page);
});
const closeServer = async () => {
  for (const res of held) res.end();
  server.closeAllConnections();
  await new Promise(resolve => server.close(resolve));
};
// Disposing the last window must leave time to report a failed assertion.
app.on('window-all-closed', () => {});
app.whenReady().then(async () => {
  try {
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    const origin = 'http://127.0.0.1:' + server.address().port;
    route = new ChatGptRoute({ homeUrl:origin+'/', initialUrl:origin+'/',
      e2eOrigin:origin, parent:()=>null, windowPresentation:{mode:'hidden'} });
    assert.deepEqual(await route.preload(), {status:'opened'});
    const windows = BrowserWindow.getAllWindows();
    assert.equal(windows.length, 1);
    const contents = windows[0].webContents;
    const initialObservation = await route.observeSignInStatus();
    assert.equal(initialObservation.state, 'authenticated');
    // Begin a second document after the original preload latch was released.
    const domReady = new Promise(resolve => contents.once('dom-ready', resolve));
    const navigation = contents.loadURL(origin+'/?retained-load=true&temporary-chat=true');
    await Promise.race([retainedRequested, navigation]);
    assert.equal(route.hasPendingReadinessDocument(),true);
    assert.equal((await route.observeSignInStatus()).state, 'unknown');
    assert.equal(route.isCurrentSignInStatus(initialObservation), false);
    releaseRetained();
    await domReady;
    assert.equal(route.hasPendingReadinessDocument(), false);
    assert.equal((await route.observeSignInStatus()).state, 'signed_out');
    // WebContents waits for the full load, which the held image prevents.
    await contents.mainFrame.executeJavaScript("document.getElementById('session-hydration').remove()");
    const current = await route.observeSignInStatus();
    assert.equal(current.state, 'authenticated');
    assert.equal(route.isCurrentSignInStatus(current), true);
    assert.equal(contents.isLoading(), true);
    // DOM readiness can precede delivery of the image request to this server.
    // Join that original request; never issue a second navigation or request.
    let heldTimer;
    await Promise.race([heldArrived,new Promise((_resolve,reject)=>{
      heldTimer=setTimeout(()=>reject(Error('Original held resource was not observed')),5000);
    })]).finally(()=>clearTimeout(heldTimer));
    assert.equal(held.size, 1);
    assert.equal(nonGetRequests, 0);
    assert.equal(windows[0].isVisible(), false);
    assert.equal(windows[0].isFocused(), false);
    writeSync(1, JSON.stringify({result:'PASS', mode:'hidden-disposable-electron',
      pendingDocumentObserved:true, transientLoginObserved:true, fullLoadFinished:false, heldSubresources:held.size,
      authenticatedCurrentDocument:true, priorObservationInvalidated:true,
      provider:'NOT_RUN', installedProfile:'NOT_TOUCHED'})+'\\n');
  } finally {
    route?.dispose();
    await closeServer();
  }
}).then(() => app.quit()).catch(error => { writeSync(2, String(error.stack)+'\\n'); app.exit(1); });
`,
      resolveDir: root,
      sourcefile: "startup-readiness-native-fixture.ts",
      loader: "ts",
    },
    outfile: entry,
    bundle: true,
    platform: "node",
    format: "esm",
    external: ["electron"],
  });
  const child = spawn(createRequire(import.meta.url)("electron"), [entry], {
    env: {
      HOME: os.homedir(),
      PATH: "/usr/bin:/bin:/usr/sbin:/sbin",
      TMPDIR: os.tmpdir(),
      ...displayEnvironment(),
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  cancellation.own(child);
  issued = true;
  let stdout = "",
    stderr = "";
  child.stdout.on("data", (chunk) => {
    stdout += chunk;
  });
  child.stderr.on("data", (chunk) => {
    stderr += chunk;
  });
  const timeout = setTimeout(() => child.kill("SIGTERM"), 45_000);
  const terminal = await new Promise((resolve, reject) => {
    child.once("error", reject);
    child.once("close", (code, signal) => {
      terminalObserved = true;
      resolve({ code, signal });
    });
  }).finally(() => clearTimeout(timeout));
  const diagnostic = `Readiness child exit code=${terminal.code}, signal=${terminal.signal}, stderr=${stderr}`;
  assert.deepEqual(terminal, { code: 0, signal: null }, diagnostic);
  let report;
  try {
    report = JSON.parse(stdout.trim());
  } catch (cause) {
    throw new Error(`Invalid readiness JSON. ${diagnostic}`, { cause });
  }
  assert.equal(report.result, "PASS");
  if (cleanupFailureFixture)
    throw new Error("Synthetic post-child cleanup failure");
  process.stdout.write(JSON.stringify(report) + "\n");
} catch (error) {
  if (
    !cleanupFailureFixture ||
    !terminalObserved ||
    error?.message !== "Synthetic post-child cleanup failure"
  )
    throw error;
  injectedFailure = true;
} finally {
  // Allow transient system readers to drain before making the first cleanup
  // decision. Incomplete observations stop immediately; persistent holders
  // still retain this fixture. Never revisit an already retained UNKNOWN.
  const inScratch = (file) =>
    file === scratch || file.startsWith(scratch + path.sep);
  const { observation, tables, holders, openFiles } =
    await settleFixtureCleanup(
      () => {
        const tables = [];
        const observation = observeProcesses((command, args, options) => {
          // Linux installs lsof in /usr/bin, macOS in /usr/sbin.
          const executable =
            process.platform === "linux" && command === "/usr/sbin/lsof"
              ? "/usr/bin/lsof"
              : command;
          const result = spawnSync(executable, args, options);
          tables.push({ command: executable, result });
          return result;
        });
        return {
          observation,
          tables,
          holders:
            observation?.processes.filter((p) => p.command.includes(scratch)) ??
            [],
          openFiles: observation?.open.filter(inScratch) ?? [],
        };
      },
      {
        now: () => performance.now(),
        delay,
        budgetMs: 5_000,
        clear: (state) =>
          Boolean(state.observation) &&
          state.holders.length === 0 &&
          state.openFiles.length === 0,
        complete: (state) => Boolean(state.observation),
      },
    );
  if (
    (!issued || terminalObserved) &&
    observation &&
    holders.length === 0 &&
    openFiles.length === 0
  ) {
    await fs.rm(scratch, { recursive: true, force: true });
    scratchRemoved = true;
  } else {
    process.stderr.write(
      `Retained owned fixture with unconfirmed cleanup: ${scratch}\n` +
        JSON.stringify({
          childTerminal: !issued || terminalObserved,
          tables: tables.map(({ command, result }) => ({
            command,
            status: result.status,
            signal: result.signal,
            error: result.error?.code ?? null,
            stderr: String(result.stderr ?? "").slice(0, 500),
          })),
          processes: holders.map(({ pid, pgid, start, command }) => ({
            pid,
            pgid,
            start,
            command: command.trim().slice(0, 300),
          })),
          openFiles: openFileHolders(
            tables.find(({ command }) => command.endsWith("lsof"))?.result,
            inScratch,
            observation?.processes ?? [],
          ),
        }) +
        "\n",
    );
    process.exitCode = 1;
  }
}

// lsof -F n still emits a `p<pid>` record before each process's files.
function openFileHolders(lsof, inScratch, processes) {
  const found = [];
  let pid = null;
  for (const line of String(lsof?.stdout ?? "").split("\n")) {
    if (line.startsWith("p")) pid = Number(line.slice(1));
    else if (line.startsWith("n/") && inScratch(line.slice(1)))
      found.push({
        pid,
        command:
          processes
            .find((p) => p.pid === pid)
            ?.command.trim()
            .slice(0, 300) ?? null,
        file: line.slice(1),
      });
  }
  return found.slice(0, 50);
}
if (cleanupFailureFixture) {
  assert.ok(
    injectedFailure && scratchRemoved,
    "Original fixture cleanup was not confirmed",
  );
  process.stdout.write(
    JSON.stringify({
      result: "PASS",
      mode: "injected-post-child-failure",
      scratchRemoved: true,
    }) + "\n",
  );
}
