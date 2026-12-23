import { execFile } from "node:child_process";
import fs from "node:fs/promises";
import path from "node:path";
import { promisify } from "node:util";
import { expect, it, vi } from "vitest";
import { drainComputerConnector } from "../../apps/desktop/connector/drain";
import {
  createQuitDrain,
  type QuitDrainReceipt,
} from "../../apps/desktop/quit/drain";
import { PrivateMcpLifecycle } from "../../src/modules/computer/infra/mcp/lifecycle";
import { tunnelFixture } from "../support/tunnel";

// Real processes owned by the real core: the fake client and what it spawns.

const execute = promisify(execFile);
type Fixture = Awaited<ReturnType<typeof tunnelFixture>>;

const column = async (pid: number, name: "pgid" | "ppid") =>
  Number(
    (
      await execute("/bin/ps", ["-p", String(pid), "-o", `${name}=`])
    ).stdout.trim(),
  );

const groupGone = (group: number) => {
  try {
    process.kill(-group, 0);
    return false;
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ESRCH") return true;
    throw error;
  }
};

async function started(fixture: Fixture, behaviour: string) {
  const result = await fixture.runtime.start(await fixture.select(behaviour));
  expect(result.state).toBe("ready");
  const leader = Number(await fs.readFile(fixture.pidFile, "utf8"));
  expect(Number.isSafeInteger(leader) && leader > 1).toBe(true);
  return { leader, group: await column(leader, "pgid") };
}

it.skipIf(process.platform !== "darwin")(
  "drains the owned connector and idle MCP within the real Quit deadline",
  async () => {
    const fixture = await tunnelFixture("farol-connector-group-");
    const { runtime, root } = fixture;
    let draining: Promise<void> | undefined;
    try {
      const { leader, group } = await started(
        fixture,
        'publish();\nprocess.on("SIGTERM", () => process.exit(0));\n',
      );
      // The anchor leads the group, apart from this process's own.
      expect(group).toBe(await column(leader, "ppid"));
      expect(group).not.toBe(await column(process.pid, "pgid"));
      // Compose real native process ownership, native MCP locks and Desktop's
      // absolute Quit deadline.
      const lifecycle = new PrivateMcpLifecycle(root);
      const digest = "d".repeat(64);
      await lifecycle.prepare(digest);
      const receipts: QuitDrainReceipt[] = [];
      let finishQuit!: () => void;
      const quitCompleted = new Promise<void>((resolve) => {
        finishQuit = resolve;
      });
      const quit = createQuitDrain({
        deadlineMs: 5_000,
        collect: () => [
          {
            name: "connector",
            close: () => {
              draining = drainComputerConnector({
                beginStop: () => lifecycle.beginStop(),
                startInFlight: null,
                waitForMcpStop: () => lifecycle.waitForStop(),
                stopConnector: () => runtime.stop(),
                closeSavedChat: async () => {},
                confirmStop: () => lifecycle.confirmStop(),
              });
              return draining;
            },
          },
        ],
        record: async (receipt) => {
          receipts.push(receipt);
        },
        quit: finishQuit,
      });
      quit.onBeforeQuit({ preventDefault: () => {} });
      await quitCompleted;
      expect(receipts).toEqual([{ drained: true, unconfirmed: [] }]);
      expect(quit.state()).toBe("done");
      expect(runtime.isRunning()).toBe(false);
      expect(groupGone(group)).toBe(true);
      expect(
        await fs.readFile(
          path.join(root, "mcp-lifecycle", `revoked-${digest}`),
          "utf8",
        ),
      ).toBe("1\n");
    } finally {
      // A deadline does not cancel the admitted drain.
      await draining?.catch(() => undefined);
      await fixture.remove();
    }
  },
  120_000,
);

// The descendant ignores or honours TERM; the leader does the other.
for (const [name, leaderTerm, childTerm] of [
  [
    "confirms the owned connector descendants are gone before reporting stop",
    "() => {}",
    "() => process.exit(0)",
  ],
  [
    "cleans a surviving descendant when the connector leader exits on SIGTERM",
    "() => process.exit(0)",
    "() => {}",
  ],
] as const)
  it(
    name,
    async () => {
      const fixture = await tunnelFixture("farol-connector-descendant-");
      try {
        const descendant = path.join(fixture.root, "descendant.cjs");
        const written = path.join(fixture.root, "descendant.pid");
        await fs.writeFile(
          descendant,
          'const fs = require("node:fs");\n' +
            `fs.writeFileSync(${JSON.stringify(written)} + ".tmp", String(process.pid));\n` +
            `fs.renameSync(${JSON.stringify(written)} + ".tmp", ${JSON.stringify(written)});\n` +
            `process.on("SIGTERM", ${childTerm});\n` +
            "setTimeout(() => process.exit(0), 30000);\n",
          { mode: 0o600 },
        );
        const { group } = await started(
          fixture,
          `spawn(process.execPath, [${JSON.stringify(descendant)}], { stdio: "ignore" });\n` +
            `process.on("SIGTERM", ${leaderTerm});\n` +
            `const ready = setInterval(() => { if (fs.existsSync(${JSON.stringify(written)})) { clearInterval(ready); publish(); } }, 20);\n`,
        );
        const child = Number(await fs.readFile(written, "utf8"));
        expect(await column(child, "pgid")).toBe(group);
        await fixture.runtime.stop();
        expect(
          groupGone(group),
          "stop must confirm the whole owned group, including the descendant",
        ).toBe(true);
        expect(fixture.runtime.isRunning()).toBe(false);
      } finally {
        await fixture.remove();
      }
    },
    120_000,
  );

// Admission that goes after the spawn ends the wait and withdraws the job. It
// stops nothing: the tunnel stays owned, and a Stop ends it.
it("keeps a spawned tunnel owned when admission is withdrawn, until Stop", async () => {
  const fixture = await tunnelFixture("farol-connector-withdrawn-");
  try {
    // A client that never publishes its health is never ready.
    const selected = await fixture.select(
      'process.on("SIGTERM", () => process.exit(0));\nsetInterval(() => {}, 1000);\n',
    );
    let spawned = false;
    const starting = fixture.runtime.start({
      ...selected,
      beforeEffect: () => {
        if (spawned) throw new Error("closed");
      },
    });
    const refused = expect(starting).rejects.toThrow("closed");
    const leader = await vi.waitFor(
      async () => {
        const pid = Number(await fs.readFile(fixture.pidFile, "utf8"));
        expect(pid > 1).toBe(true);
        return pid;
      },
      { timeout: 10_000, interval: 20 },
    );
    const group = await column(leader, "pgid");
    spawned = true;
    await refused;
    // Long enough for the withdraw to arrive and Go to act on it.
    await new Promise((resolve) => setTimeout(resolve, 500));
    expect(groupGone(group)).toBe(false);
    expect(fixture.runtime.isRunning()).toBe(true);
    await fixture.runtime.stop();
    expect(groupGone(group)).toBe(true);
    await vi.waitFor(() => expect(fixture.runtime.isRunning()).toBe(false));
  } finally {
    await fixture.remove();
  }
}, 120_000);

it("leaves no tunnel process when the core is killed", async () => {
  const fixture = await tunnelFixture("farol-connector-eof-");
  try {
    const { group } = await started(
      fixture,
      'publish();\nprocess.on("SIGTERM", () => {});\n',
    );
    // The anchor's parent is the core this test started.
    const core = await column(group, "ppid");
    expect(core).toBeGreaterThan(1);
    expect(core).not.toBe(process.pid);
    process.kill(core, "SIGKILL");
    await vi.waitFor(() => expect(groupGone(group)).toBe(true), {
      timeout: 5_000,
      interval: 20,
    });
    // Gone, but never confirmed: the desktop can ask no one.
    await expect(fixture.runtime.stop()).rejects.toThrow(
      "CONNECTOR_STOP_UNCONFIRMED",
    );
  } finally {
    await fixture.remove();
  }
}, 120_000);
