import { spawn } from "node:child_process";
import { once } from "node:events";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { pathToFileURL } from "node:url";

import { afterEach, beforeEach, describe, expect, it } from "vitest";

const library = pathToFileURL(
  path.resolve("tests/e2e/lib/disposable-profile.mjs"),
).href;

// A runner over one profile whose application is a plain child. It says what
// it made, and then waits to be ended.
const runner = (launch, then) => `
  import fs from "node:fs";
  import path from "node:path";
  import { spawn } from "node:child_process";
  import { createDisposableProfile } from ${JSON.stringify(library)};
  const [temporary, evidence] = process.argv.slice(1);
  const profile = createDisposableProfile(temporary, evidence);
  profile.installProcessHandlers();
  process.on("SIGTERM", () => process.exit(143));
  const store = path.join(profile.home, "state", "live-tasks");
  fs.mkdirSync(store, { recursive: true });
  fs.writeFileSync(path.join(store, "live-tasks.json"), "saved");
  profile.record([
    path.join(store, "live-tasks.json"),
    path.join(profile.home, "state", "last-quit.json"),
  ]);
  const child = spawn(process.execPath, ["-e", "setInterval(() => {}, 1000)"]);
  const started = profile.start(${launch});
  fs.chmodSync(store, 0o500);
  setInterval(() => {}, 1000);
  await new Promise((resolve) => setImmediate(resolve));
  process.stdout.write(JSON.stringify({ home: profile.home, pid: child.pid }) + "\\n");
  ${then}
`;
const answered = "async () => ({ process: () => child })";

let root, temporary, evidence, neighbour, started;
beforeEach(() => {
  root = fs.mkdtempSync(path.join(os.tmpdir(), "disposable-profile-"));
  temporary = path.join(root, "tmp");
  evidence = path.join(root, "evidence");
  neighbour = path.join(temporary, "farol-e2e-home-other");
  fs.mkdirSync(neighbour, { recursive: true });
  fs.mkdirSync(evidence);
  started = null;
});
afterEach(() => {
  if (started)
    try {
      process.kill(started.pid, "SIGKILL");
    } catch (error) {
      if (error.code !== "ESRCH") throw error;
    }
  if (started && fs.existsSync(started.home))
    fs.chmodSync(path.join(started.home, "state/live-tasks"), 0o700);
  fs.rmSync(root, { recursive: true, force: true });
});

async function run(source, signal) {
  const child = spawn(
    process.execPath,
    ["--input-type=module", "-e", source, temporary, evidence],
    { stdio: ["ignore", "pipe", "inherit"] },
  );
  const exit = once(child, "exit");
  const [line] = await once(child.stdout, "data");
  started = JSON.parse(line.toString());
  if (signal) child.kill(signal);
  return (await exit)[0];
}

describe("the disposable profile of a run", () => {
  it.each([
    ["a signal", "", "SIGTERM", 143],
    ["an exit of the runner", "process.exit(7);", null, 7],
  ])(
    "is removed on %s, after its application and with its records kept",
    async (_, then, signal, code) => {
      expect(await run(runner(answered, then), signal)).toBe(code);
      expect(fs.readdirSync(temporary)).toEqual(["farol-e2e-home-other"]);
      expect(fs.readdirSync(evidence)).toEqual(["live-tasks.json"]);
      expect(
        fs.readFileSync(path.join(evidence, "live-tasks.json"), "utf8"),
      ).toBe("saved");
    },
  );

  it("stays while nobody knows whether an application runs on it", async () => {
    expect(
      await run(runner("() => new Promise(() => {})", ""), "SIGTERM"),
    ).toBe(143);
    expect(fs.existsSync(started.home)).toBe(true);
  });

  it("stays when another directory has taken its place", async () => {
    const swap = `
      fs.renameSync(profile.home, profile.home + "-moved");
      fs.mkdirSync(path.join(profile.home, "state/live-tasks"), { recursive: true });
      process.exit(0);`;
    await run(runner(answered, swap), null);
    expect(fs.existsSync(started.home)).toBe(true);
    fs.chmodSync(`${started.home}-moved/state/live-tasks`, 0o700);
  });
});
