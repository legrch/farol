// Go's context owner behind the real wire, for tests that drive it as the
// desktop does, on any platform they run on. The peer is built once for a test
// process.
import fs from "node:fs/promises";
import { rmSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import type { ChildProcess } from "node:child_process";
import { ContextSessionBridge } from "../../apps/desktop/bridge/session";
import type { Client } from "../../apps/desktop/bridge/client";
import {
  createCodexContextController,
  type CodexContextController,
  type CodexContextControllerOptions,
} from "../../apps/desktop/provider/context";
import { buildContextCore, startContextCore } from "../../tooling/context-core";

// A first build of the core takes a while.
export const CONTEXT_CORE_MS = 600_000;

let built: Promise<string> | undefined;

export function contextExecutable(): Promise<string> {
  return (built ??= (async () => {
    const directory = await fs.mkdtemp(
      path.join(await fs.realpath(os.tmpdir()), "farol-context-core-"),
    );
    process.once("exit", () =>
      rmSync(directory, { recursive: true, force: true }),
    );
    return buildContextCore(directory, "./tests/fixtures/context-session");
  })());
}

export type ContextOwner = Readonly<{
  controller: CodexContextController;
  core: Client;
  // The core ends where it stands, as in a crash.
  kill(): void;
  close(): Promise<void>;
}>;

export type ContextOwnerOptions = Omit<
  CodexContextControllerOptions,
  "connect" | "ownerId" | "providerProfileId"
>;

// `root` is an existing private directory; a second owner over it, after the
// first ended, opens the same store.
export async function openContextOwner(
  root: string,
  options: ContextOwnerOptions,
): Promise<ContextOwner> {
  const core = await startContextCore(await contextExecutable(), root);
  let session: ContextSessionBridge | null = null;
  const controller = await createCodexContextController({
    ownerId: "owner-desktop",
    providerProfileId: "profile-isolated-farol",
    connect: (callbacks) =>
      (session = new ContextSessionBridge(core, callbacks)),
    ...options,
  });
  if (!controller) throw new Error("CONTEXT_OWNER_UNAVAILABLE");
  return {
    controller,
    core,
    kill: () => {
      (core as unknown as { child: ChildProcess }).child.kill("SIGKILL");
    },
    close: async () => {
      void (session as ContextSessionBridge | null)?.close();
      await core.close().catch(() => undefined);
    },
  };
}
