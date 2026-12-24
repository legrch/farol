// A real Go core over a private profile of its own, without Electron, for the
// probes and tests that reach Go's context owner as the desktop does. The
// product core takes a state directory only with a macOS profile, so what has to
// run elsewhere builds the tests/fixtures/context-session peer instead.
import { execFile } from "node:child_process";
import { mkdir, mkdtemp, stat } from "node:fs/promises";
import path from "node:path";
import { promisify } from "node:util";
import { spawnCore } from "../apps/desktop/bridge/client.ts";
import type { Client } from "../apps/desktop/bridge/client.ts";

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

// `root` is an existing private directory. Each start has a profile of its own
// and they share the state under `root`, which holds the context store: the
// next start sees what the last one left, as after a crash. A profile itself
// reopens only after a retirement, which a plain start does not do.
export async function startContextCore(
  executable: string,
  root: string,
): Promise<Client> {
  const run = await mkdtemp(path.join(root, "run-"));
  const profile = path.join(run, "profile");
  const home = path.join(run, "home");
  const state = path.join(root, "state");
  // The profile's own roots, which the product's qualification requires.
  const children = ["computer", "chat", "task"].map((name) =>
    path.join(profile, name),
  );
  for (const directory of [profile, home, state, ...children]) {
    await mkdir(directory, { recursive: true, mode: 0o700 });
  }
  const identity = await stat(profile, { bigint: true });
  const profileId = "profile-context-core";
  // A plain `go build` names itself "development".
  const buildId = "development";
  return spawnCore(executable, profileId, buildId, 30_000, {
    profile: {
      beforeSpawn: () => ({
        state: "qualified",
        binding: {
          profileId,
          root: profile,
          device: String(identity.dev),
          inode: String(identity.ino),
          home,
        },
      }),
      close: () => ({ state: "closed" }),
    },
    ownerId: "owner-context-core",
    computerId: "computer-context-core",
    storeMode: "create",
    stateDirectory: state,
  });
}
