// The desktop's Codex search as the product composes it: the real `farol
// serve`, built from this tree, over the real frames. It runs on Linux only:
// on a Mac the fixed places are the owner's installed applications.
import { execFileSync } from "node:child_process";
import {
  chmod,
  mkdir,
  mkdtemp,
  realpath,
  rm,
  writeFile,
} from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll, describe, expect, it } from "vitest";

import type { Client } from "../../apps/desktop/engine/bridge/client";
import { unstatedProfile } from "../../apps/desktop/engine/bridge/handshake";
import { spawnCore } from "../../apps/desktop/engine/bridge/spawn";
import { CodexDiscoveryBridge } from "../../apps/desktop/engine/bridge/task/discovery";
import { profileParent } from "../support/settings";

describe.runIf(process.platform === "linux")("Codex search over Go", () => {
  let root = "";
  let client: Client | undefined;
  let installed = "";
  // Apart from the search's own files: a profile admits no ancestor that others
  // may write, which the shared temporary directory is.
  let state = "";

  beforeAll(async () => {
    root = await realpath(await mkdtemp(path.join(os.tmpdir(), "farol-find-")));
    const binary = path.join(root, "farol");
    execFileSync("go", ["build", "-o", binary, "./apps/engine/cmd/farol"], {
      cwd: path.resolve(import.meta.dirname, "../.."),
    });
    const x64 = process.arch === "x64";
    installed = path.join(
      root,
      "home/.nvm/versions/node/v1/lib/node_modules/@openai/codex/node_modules",
      `@openai/codex-darwin-${x64 ? "x64" : "arm64"}/vendor`,
      `${x64 ? "x86_64" : "aarch64"}-apple-darwin/bin/codex`,
    );
    await mkdir(path.dirname(installed), { recursive: true });
    await writeFile(installed, "#!/bin/sh\nexit 0\n");
    await chmod(installed, 0o755);
    // The core reads the account's home from its environment.
    const home = process.env.HOME;
    process.env.HOME = path.join(root, "home");
    try {
      state = await realpath(
        await mkdtemp(path.join(profileParent(), "farol-find-state-")),
      );
      client = await spawnCore(binary, unstatedProfile, "development", 15_000, {
        stateDirectory: state,
        home: path.join(root, "home"),
        ownerId: "owner-desktop",
      });
    } finally {
      process.env.HOME = home;
    }
  }, 300_000);

  afterAll(async () => {
    await client?.close();
    if (state) await rm(state, { recursive: true, force: true });
    if (root) await rm(root, { recursive: true, force: true });
  });

  const found = async () =>
    (await new CodexDiscoveryBridge(client!).discover()).candidates.find(
      (candidate) => candidate.path === installed,
    );

  it("never offers without the owner where no signature can be judged", async () => {
    expect(await found()).toMatchObject({
      requestedPath: installed,
      source: "npm-global",
      origin: "unknown",
      verdict: "needs-owner-choice",
      bytes: 17,
    });
  });

  it("refuses a file that others may write", async () => {
    await chmod(installed, 0o777);
    expect(await found()).toMatchObject({
      verdict: "refused",
      refusalReason: "world-or-group-writable",
    });
  });
});
