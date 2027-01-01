// Go's context owner behind the real wire, for tests that drive it as the
// desktop does, on any platform they run on. The peer is built once for a test
// process.
import fs from "node:fs/promises";
import { afterAll } from "vitest";
import os from "node:os";
import path from "node:path";
import type { Client } from "../../apps/desktop/engine/bridge/client";
import { buildContextCore, startContextCore } from "../../tooling/context-core";

// A first build of the core takes a while.
export const CONTEXT_CORE_MS = 600_000;

let built: Promise<string> | undefined;
let directory: string | undefined;

afterAll(async () => {
  if (directory) await fs.rm(directory, { recursive: true, force: true });
  built = undefined;
  directory = undefined;
});

function contextExecutable(): Promise<string> {
  return (built ??= (async () => {
    directory = await fs.mkdtemp(
      path.join(await fs.realpath(os.tmpdir()), "farol-context-core-"),
    );
    return buildContextCore(directory, "./tests/fixtures/context-session");
  })());
}

// A core over `root`, an existing private directory; a second one, after the
// first ended, opens the same store. `left` is the context an earlier version
// left in it, laid before the core serves.
export async function startContextOwner(
  root: string,
  left: "" | "settled" | "sent" = "",
): Promise<Client> {
  const executable = await contextExecutable();
  process.env.CONTEXT_SESSION_LEFT = left;
  try {
    return await startContextCore(executable, root);
  } finally {
    delete process.env.CONTEXT_SESSION_LEFT;
  }
}
