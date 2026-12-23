import { spawn } from "node:child_process";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import { SHELL_WATCHDOG_SOURCE } from "../../src/modules/computer/infra/native/watchdog";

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

function started(command: string, authorityDeadlineAt: number, cwd: string) {
  const watchdog = spawn(process.execPath, ["-e", SHELL_WATCHDOG_SOURCE], {
    detached: true,
    stdio: ["ignore", "ignore", "ignore", "ipc"],
  });
  const events: string[] = [];
  const ready = new Promise<number>((resolve, reject) => {
    watchdog.on("error", reject);
    watchdog.on("message", (message: unknown) => {
      const event = message as { type: string; pid?: number };
      events.push(event.type);
      if (event.type === "ready" && event.pid) resolve(event.pid);
    });
  });
  const exited = new Promise<void>((resolve) =>
    watchdog.once("exit", () => resolve()),
  );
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
  return { watchdog, events, ready, exited };
}

describe.skipIf(process.platform !== "darwin")(
  "native shell watchdog lifetime",
  () => {
    it("never spawns a command after the absolute authority deadline", async () => {
      const workspace = await directory();
      const watchdog = spawn(process.execPath, ["-e", SHELL_WATCHDOG_SOURCE], {
        detached: true,
        stdio: ["ignore", "ignore", "ignore", "ipc"],
      });
      const events: string[] = [];
      const messages: unknown[] = [];
      watchdog.on("message", (message: unknown) => {
        events.push((message as { type: string }).type);
        messages.push(message);
      });
      try {
        const exited = new Promise<void>((resolve) =>
          watchdog.once("exit", () => resolve()),
        );
        watchdog.send({
          type: "start",
          executable: "/bin/zsh",
          args: ["-c", "printf forbidden > missed-deadline.txt"],
          cwd: workspace,
          environment: { PATH: "/usr/bin:/bin" },
          authorityDeadlineAt: Date.now() - 1,
          commandDeadlineAt: Date.now() + 30_000,
          stdin: "",
        });
        await exited;
        expect(events).toContain("deadline");
        expect(events).toContain("close");
        expect(events).not.toContain("ready");
        expect(messages).toContainEqual({
          type: "close",
          code: null,
          signal: null,
          reason: "deadline-before-spawn",
        });
        expect(watchdog.exitCode !== null || watchdog.signalCode !== null).toBe(
          true,
        );
        await expect(
          fs.stat(path.join(workspace, "missed-deadline.txt")),
        ).rejects.toMatchObject({ code: "ENOENT" });
      } finally {
        if (watchdog.connected) watchdog.send({ type: "stop" });
      }
    });

    it("terminates its owned process group when the MCP control channel disappears", async () => {
      const watchdog = spawn(process.execPath, ["-e", SHELL_WATCHDOG_SOURCE], {
        detached: true,
        stdio: ["ignore", "ignore", "ignore", "ipc"],
      });
      try {
        const ready = new Promise<number>((resolve, reject) => {
          watchdog.on("error", reject);
          watchdog.on("message", (message: unknown) => {
            const event = message as { type?: string; pid?: number };
            if (event.type === "ready" && event.pid) resolve(event.pid);
          });
        });
        watchdog.send({
          type: "start",
          executable: "/bin/zsh",
          args: ["-c", "sleep 20"],
          cwd: os.tmpdir(),
          environment: { PATH: "/usr/bin:/bin" },
          authorityDeadlineAt: Date.now() + 60_000,
          commandDeadlineAt: Date.now() + 30_000,
          stdin: "",
        });
        const ownedPid = await ready;
        expect(() => process.kill(ownedPid, 0)).not.toThrow();
        const exited = new Promise<void>((resolve) =>
          watchdog.once("exit", () => resolve()),
        );
        watchdog.disconnect();
        await exited;
        expect(() => process.kill(-watchdog.pid!, 0)).toThrow();
      } finally {
        if (watchdog.connected) watchdog.send({ type: "stop" });
      }
    });

    it("stops a running command at the absolute authority deadline, not at its timeout", async () => {
      const run = started("sleep 20", Date.now() + 2_000, await directory());
      try {
        const pid = await run.ready;
        await run.exited;
        expect(run.events).toContain("deadline");
        expect(run.events).toContain("close");
        expect(() => process.kill(pid, 0)).toThrow();
      } finally {
        if (run.watchdog.connected) run.watchdog.send({ type: "stop" });
      }
    });
  },
);
