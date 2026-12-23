import { spawn } from "node:child_process";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import { SHELL_WATCHDOG_SOURCE } from "../../src/modules/computer/infra/native/watchdog";

// Bounds a hung controller: its readiness, its exit and its teardown each get
// this long.
const CONTROLLER_DEADLINE_MS = 10_000;

const roots: string[] = [];

afterEach(async () => {
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

async function directory() {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-watchdog-")),
  );
  roots.push(root);
  return root;
}

async function bounded<T>(work: Promise<T>, step: "READY" | "EXIT") {
  let timer: NodeJS.Timeout | undefined;
  try {
    return await Promise.race([
      work,
      new Promise<never>((_, reject) => {
        timer = setTimeout(
          () => reject(new Error(`WATCHDOG_${step}_DEADLINE`)),
          CONTROLLER_DEADLINE_MS,
        );
      }),
    ]);
  } finally {
    clearTimeout(timer);
  }
}

function started(command: string, authorityDeadlineAt: number, cwd: string) {
  const watchdog = spawn(process.execPath, ["-e", SHELL_WATCHDOG_SOURCE], {
    detached: true,
    stdio: ["ignore", "ignore", "ignore", "ipc"],
  });
  const messages: Array<{ type: string; pid?: number }> = [];
  const ended = new Promise<void>((resolve) => {
    watchdog.once("exit", () => resolve());
    // A controller that never started emits no exit.
    watchdog.on("error", () => {
      if (watchdog.pid === undefined) resolve();
    });
  });
  const ready = new Promise<number>((resolve, reject) => {
    watchdog.on("message", (message: unknown) => {
      const event = message as { type: string; pid?: number };
      messages.push(event);
      if (event.type === "ready" && event.pid) resolve(event.pid);
    });
    watchdog.once("error", reject);
    watchdog.once("exit", (code, signal) =>
      reject(new Error(`WATCHDOG_EXITED_BEFORE_READY:${code ?? signal}`)),
    );
  });
  // Not every test awaits readiness.
  ready.catch(() => undefined);
  watchdog.send({
    type: "start",
    executable: "/bin/zsh",
    args: ["-c", command],
    cwd,
    environment: { PATH: "/usr/bin:/bin" },
    authorityDeadlineAt,
    commandDeadlineAt: Date.now() + 30_000,
    stdin: "",
  });
  const exited = () => bounded(ended, "EXIT");
  return {
    watchdog,
    messages,
    events: () => messages.map((message) => message.type),
    ready: () => bounded(ready, "READY"),
    exited,
    // Losing the channel tells the controller to end its own process group.
    async close() {
      if (watchdog.connected) watchdog.disconnect();
      try {
        await exited();
      } catch (error) {
        process.kill(-watchdog.pid!, "SIGKILL");
        throw error;
      }
    },
  };
}

describe.skipIf(process.platform !== "darwin")(
  "native shell watchdog lifetime",
  () => {
    it("never spawns a command after the absolute authority deadline", async () => {
      const workspace = await directory();
      const run = started(
        "printf forbidden > missed-deadline.txt",
        Date.now() - 1,
        workspace,
      );
      try {
        await run.exited();
        await expect(run.ready()).rejects.toThrow(
          "WATCHDOG_EXITED_BEFORE_READY",
        );
        expect(run.events()).toContain("deadline");
        expect(run.events()).toContain("close");
        expect(run.events()).not.toContain("ready");
        expect(run.messages).toContainEqual({
          type: "close",
          code: null,
          signal: null,
          reason: "deadline-before-spawn",
        });
        expect(
          run.watchdog.exitCode !== null || run.watchdog.signalCode !== null,
        ).toBe(true);
        await expect(
          fs.stat(path.join(workspace, "missed-deadline.txt")),
        ).rejects.toMatchObject({ code: "ENOENT" });
      } finally {
        await run.close();
      }
    });

    it("terminates its owned process group when the MCP control channel disappears", async () => {
      const run = started("sleep 20", Date.now() + 60_000, os.tmpdir());
      try {
        const ownedPid = await run.ready();
        expect(() => process.kill(ownedPid, 0)).not.toThrow();
        run.watchdog.disconnect();
        await run.exited();
        expect(() => process.kill(-run.watchdog.pid!, 0)).toThrow();
      } finally {
        await run.close();
      }
    });

    it("stops a running command at the absolute authority deadline, not at its timeout", async () => {
      const run = started("sleep 20", Date.now() + 2_000, await directory());
      try {
        const pid = await run.ready();
        await run.exited();
        expect(run.events()).toContain("deadline");
        expect(run.events()).toContain("close");
        expect(() => process.kill(pid, 0)).toThrow();
      } finally {
        await run.close();
      }
    });
  },
);
