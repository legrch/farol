// A real Go core over a private profile of its own, without Electron, for the
// probes and tests that reach Go's context owner as the desktop does. The
// product core takes a state directory only with a macOS profile, so what has to
// run elsewhere builds the tests/fixtures/context-session peer instead.
import { execFile } from "node:child_process";
import { mkdir, mkdtemp, rm } from "node:fs/promises";
import path from "node:path";
import { promisify } from "node:util";
import type { Client } from "../apps/desktop/engine/bridge/client.ts";
import { unstatedProfile } from "../apps/desktop/engine/bridge/channel/handshake.ts";
import { spawnCore } from "../apps/desktop/engine/bridge/process/spawn.ts";

const run = promisify(execFile);

export async function buildContextCore(
  directory: string,
  command = "./apps/engine/cmd/farol",
): Promise<string> {
  const output = path.join(directory, "farol-backend");
  await run("go", ["build", "-p", "2", "-o", output, command], {
    // Run from the repository root, as the probes and tests are.
    cwd: process.cwd(),
    env: { ...process.env, CGO_ENABLED: "0" },
  });
  return output;
}

// The one Computer of every start: a new Computer must be named by a version 4
// UUID, and the settings of an earlier start keep its name.
const computerId = "c0a7e000-0000-4000-8000-000000000001";

// `root` is an existing private directory. The starts share the state under it,
// which holds the context store: the next start sees what the last one left, as
// after a crash. Each start has a new native profile there, as a profile itself
// reopens only after a retirement, which a plain start does not do.
export async function startContextCore(
  executable: string,
  root: string,
): Promise<Client> {
  const run = await mkdtemp(path.join(root, "run-"));
  const home = path.join(run, "home");
  const state = path.join(root, "state");
  for (const directory of [home, state])
    await mkdir(directory, { recursive: true, mode: 0o700 });
  await rm(path.join(state, "go-core"), { recursive: true, force: true });
  // A plain `go build` names itself "development".
  return spawnCore(executable, unstatedProfile, "development", 30_000, {
    stateDirectory: state,
    home,
    ownerId: "owner-context-core",
    computerId,
  });
}
