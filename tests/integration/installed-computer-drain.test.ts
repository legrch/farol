import { afterEach, describe, expect, it, vi } from "vitest";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import {
  drainInstalledComputer,
  drainInstalledComputerWork,
  type ComputerUpdateDrainPorts,
} from "../../src/apps/desktop/installed-computer-drain";
import { CODEX_TASK_LIFETIME_MS } from "../../src/modules/chat/infra/repo/journal";
import type { ProductSettings } from "../../src/pkg/product-settings/contract";
import {
  LifetimeFailure,
  LifetimeUnanswered,
  type LifetimeBridge,
} from "../../apps/desktop/bridge/lifetime";
import { ComputerLifetime } from "../../apps/desktop/connector/lifetime";

function fixture() {
  const events: string[] = [];
  const ports: ComputerUpdateDrainPorts = {
    exclusive: async (work) => {
      events.push("fenced");
      try {
        return await work();
      } finally {
        events.push("released");
      }
    },
    desktopWorkSettled: vi.fn(async () => true),
    taskKeys: vi.fn(async () => []),
    stillCurrent: vi.fn(() => true),
    stopOwnedClients: vi.fn(async () => {
      events.push("drained");
    }),
  };
  return { ports, events };
}
describe("installed Computer drain (injected clients, no live provider)", () => {
  it("preserves the connector when the durable Desktop report is not settled", async () => {
    const f = fixture();
    vi.mocked(f.ports.desktopWorkSettled).mockImplementation(async () => {
      expect(f.events).toEqual(["fenced"]);
      return false;
    });
    await expect(drainInstalledComputerWork(f.ports)).resolves.toEqual({
      ok: false,
      code: "UPDATE_WORK_PENDING",
    });
    expect(f.ports.stopOwnedClients).not.toHaveBeenCalled();
    expect(f.events).toEqual(["fenced", "released"]);
  });
  it("preserves the connector if the durable Desktop read throws", async () => {
    const f = fixture();
    vi.mocked(f.ports.desktopWorkSettled).mockRejectedValue(
      new Error("fixture"),
    );
    expect((await drainInstalledComputerWork(f.ports)).ok).toBe(false);
    expect(f.ports.stopOwnedClients).not.toHaveBeenCalled();
    expect(f.events).toEqual(["fenced", "released"]);
  });
  it("drains an idle connector where no task of an earlier release may run", async () => {
    const f = fixture();
    await expect(drainInstalledComputerWork(f.ports)).resolves.toEqual({
      ok: true,
    });
    expect(f.events).toEqual(["fenced", "drained", "released"]);
    expect(f.ports.desktopWorkSettled).toHaveBeenCalledOnce();
  });
  it("waits for a task that may still run and leaves the connector as it is", async () => {
    const f = fixture();
    vi.mocked(f.ports.taskKeys).mockResolvedValue(["original-dispatch"]);
    await expect(drainInstalledComputerWork(f.ports)).resolves.toEqual({
      ok: false,
      code: "UPDATE_TASK_ROUTE_NEEDS_DRAIN",
    });
    expect(f.ports.stopOwnedClients).not.toHaveBeenCalled();
    expect(f.events).toEqual(["fenced", "released"]);
  });
  it("names an expired Quit fence after the records were looked at", async () => {
    const f = fixture();
    let current = true;
    vi.mocked(f.ports.stillCurrent).mockImplementation(() => current);
    vi.mocked(f.ports.taskKeys).mockImplementation(async () => {
      current = false;
      return ["original-dispatch"];
    });
    await expect(drainInstalledComputerWork(f.ports)).resolves.toEqual({
      ok: false,
      code: "UPDATE_STATE_UNREADABLE",
    });
    expect(f.ports.stopOwnedClients).not.toHaveBeenCalled();
  });
  // The core reads the records under its fence. Its refusal is the one answer
  // that says work is pending; what it could not read, or did not say, is not.
  it.each([
    [
      "an unsettled file mutation",
      new LifetimeFailure("refused", "UPDATE_WORK_PENDING"),
      "UPDATE_WORK_PENDING",
    ],
    [
      "records it cannot read",
      new LifetimeFailure("unavailable", "COMPUTER_MUTATION_STORE_UNAVAILABLE"),
      "UPDATE_WORK_DRAIN_UNCONFIRMED",
    ],
    [
      "a fence it could not give up",
      new LifetimeFailure("unknown", "COMPUTER_EXECUTION_FENCE_RELEASE_FAILED"),
      "UPDATE_WORK_DRAIN_UNCONFIRMED",
    ],
    [
      "running work",
      new LifetimeFailure("refused", "EXECUTION_FENCE_ACTIVE_COMPUTER_WORK"),
      "UPDATE_WORK_DRAIN_UNCONFIRMED",
    ],
    [
      "an answer that says pending and no refusal",
      new LifetimeFailure("unknown", "UPDATE_WORK_PENDING"),
      "UPDATE_WORK_DRAIN_UNCONFIRMED",
    ],
    [
      "a lost answer",
      new LifetimeUnanswered("COMPUTER_MCP_LIFECYCLE_UNCONFIRMED"),
      "UPDATE_WORK_DRAIN_UNCONFIRMED",
    ],
  ])("leaves the connector running over %s", async (_, refusal, code) => {
    const f = fixture();
    const core = {
      drain: vi.fn(async (): Promise<void> => {
        throw refusal;
      }),
      release: vi.fn(async () => undefined),
    };
    const lifetime = new ComputerLifetime(
      () => core as unknown as LifetimeBridge,
    );
    const ports: ComputerUpdateDrainPorts = {
      ...f.ports,
      exclusive: (work) => lifetime.drained(work),
    };
    expect(await drainInstalledComputerWork(ports)).toEqual({
      ok: false,
      code,
    });
    expect(f.ports.desktopWorkSettled).not.toHaveBeenCalled();
    expect(f.ports.stopOwnedClients).not.toHaveBeenCalled();
    expect(core.release).not.toHaveBeenCalled();
    // The same core is asked again, and a drain it grants goes through.
    core.drain.mockResolvedValue(undefined);
    expect(await drainInstalledComputerWork(ports)).toEqual({ ok: true });
    expect(core.release).toHaveBeenCalledOnce();
  });
  it("fails closed on records that cannot be listed", async () => {
    const f = fixture();
    vi.mocked(f.ports.taskKeys).mockRejectedValue(new Error("fixture"));
    await expect(drainInstalledComputerWork(f.ports)).resolves.toEqual({
      ok: false,
      code: "UPDATE_WORK_DRAIN_UNCONFIRMED",
    });
    expect(f.ports.stopOwnedClients).not.toHaveBeenCalled();
  });
  it("rechecks binding after awaited reads and preserves unknown drain failure", async () => {
    const f = fixture();
    vi.mocked(f.ports.stillCurrent).mockReturnValue(false);
    expect((await drainInstalledComputerWork(f.ports)).ok).toBe(false);
    expect(f.ports.stopOwnedClients).not.toHaveBeenCalled();
    vi.mocked(f.ports.stillCurrent).mockReturnValue(true);
    vi.mocked(f.ports.stopOwnedClients).mockRejectedValue(new Error("fixture"));
    expect((await drainInstalledComputerWork(f.ports)).ok).toBe(false);
  });
});

const roots: string[] = [];
afterEach(async () => {
  vi.restoreAllMocks();
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});
async function root() {
  const value = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-update-idle-")),
  );
  roots.push(value);
  return value;
}
const key = "019b0000-0000-4000-8000-000000000017";
// A Codex task issued by an earlier release outlives every control for its route:
// no window renews or clears it, and Farol cannot ask it whether it is idle. The
// update waits while the route's grant runs, and otherwise as long as a grant of
// the task's newest record could last.
describe("a task an earlier release issued", () => {
  async function issued() {
    const directory = await root();
    const task = path.join(directory, "codex-task-journal", key);
    await fs.mkdir(task, { recursive: true, mode: 0o700 });
    for (const name of ["reservation.json", "thread-intent.json"])
      await fs.writeFile(path.join(task, name), "{}\n", { mode: 0o600 });
    return directory;
  }
  /** Sets when everything in the journal was last written. */
  async function written(directory: string, at: number) {
    const task = path.join(directory, "codex-task-journal", key);
    for (const name of await fs.readdir(task))
      await fs.utimes(path.join(task, name), at / 1_000, at / 1_000);
    await fs.utimes(task, at / 1_000, at / 1_000);
    return task;
  }
  const aged = () => Date.now() - CODEX_TASK_LIFETIME_MS - 1_000;
  const drain = async (
    taskRoute: object | null,
    generation = 1,
    prepare: (directory: string) => Promise<unknown> = async () => undefined,
  ) => {
    const directory = await issued();
    await prepare(directory);
    const stopOwnedClients = vi.fn(async () => undefined);
    const drained = await drainInstalledComputer({
      root: directory,
      settings: {
        nativeHosts: { generation, codex: null, taskRoute },
      } as unknown as ProductSettings,
      desktopWorkSettled: async () => true,
      stillCurrent: () => true,
      stopOwnedClients,
      drained: (work) => work(),
    });
    return { drained, stopped: stopOwnedClients.mock.calls.length };
  };
  const running = () => ({
    hostGeneration: 1,
    expiresAt: Date.now() + 60_000,
  });
  // A route of an earlier host generation is set aside, and its grant still runs.
  it.each<[string, number, (directory: string) => Promise<unknown>]>([
    ["just written", 1, async () => undefined],
    ["written long ago", 1, (directory) => written(directory, aged())],
    ["of a route set aside", 2, (directory) => written(directory, aged())],
    [
      "without any record",
      1,
      async (directory) => {
        const task = path.join(directory, "codex-task-journal", key);
        for (const name of await fs.readdir(task))
          await fs.rm(path.join(task, name));
        await fs.utimes(task, aged() / 1_000, aged() / 1_000);
      },
    ],
  ])(
    "waits for a task %s while the grant of the saved route runs",
    async (_, generation, prepare) => {
      expect(await drain(running(), generation, prepare)).toEqual({
        drained: { ok: false, code: "UPDATE_TASK_ROUTE_NEEDS_DRAIN" },
        stopped: 0,
      });
    },
  );
  it("goes by the age of the newest record once the grant of the route is over", async () => {
    const over = { hostGeneration: 1, expiresAt: Date.now() - 60_000 };
    expect(await drain(over)).toEqual({
      drained: { ok: false, code: "UPDATE_TASK_ROUTE_NEEDS_DRAIN" },
      stopped: 0,
    });
    for (const generation of [1, 2])
      expect(
        await drain(over, generation, (directory) =>
          written(directory, aged()),
        ),
      ).toEqual({ drained: { ok: true }, stopped: 1 });
  });
  it.each([
    [
      "that cannot be read",
      async (directory: string) => {
        const journal = path.join(directory, "codex-task-journal");
        const [task] = await fs.readdir(journal);
        await fs.rename(
          path.join(journal, task!),
          path.join(directory, "moved"),
        );
        await fs.symlink(
          path.join(directory, "moved"),
          path.join(journal, task!),
        );
      },
    ],
    [
      "in a folder others may read",
      (directory: string) =>
        fs.chmod(path.join(directory, "codex-task-journal"), 0o755),
    ],
  ])("does not wait for records %s long after the route", async (_, spoil) => {
    const held = { hostGeneration: 1, expiresAt: Date.now() - 60_000 };
    expect((await drain(held, 1, spoil)).drained.ok).toBe(false);
    const long = { hostGeneration: 1, expiresAt: Date.now() - 13 * 3_600_000 };
    expect(await drain(long, 1, spoil)).toEqual({
      drained: { ok: true },
      stopped: 1,
    });
  });
  it.each([
    ["a folder others may read", 0o755],
    ["no folder", null],
  ])("holds the update back over records in %s", async (_, mode) => {
    const refused = await drain(null, 1, async (directory) => {
      await written(directory, aged());
      const journal = path.join(directory, "codex-task-journal");
      if (mode !== null) return fs.chmod(journal, mode);
      await fs.rm(journal, { recursive: true });
      await fs.writeFile(journal, "", { mode: 0o600 });
    });
    expect(refused).toEqual({
      drained: { ok: false, code: "UPDATE_WORK_DRAIN_UNCONFIRMED" },
      stopped: 0,
    });
  });
  it("creates nothing and takes no saved preference for a task", async () => {
    const directory = await root();
    const stopOwnedClients = vi.fn(async () => undefined);
    const update = () =>
      drainInstalledComputer({
        root: directory,
        settings: {
          nativeHosts: { generation: 1, codex: null, taskRoute: running() },
        } as unknown as ProductSettings,
        desktopWorkSettled: async () => true,
        stillCurrent: () => true,
        stopOwnedClients,
        drained: (work) => work(),
      });
    const journal = path.join(directory, "codex-task-journal");
    expect(await update()).toEqual({ ok: true });
    await expect(fs.lstat(journal)).rejects.toHaveProperty("code", "ENOENT");
    await fs.mkdir(
      path.join(journal, `project-preference-selections-${"a".repeat(64)}`),
      { recursive: true, mode: 0o700 },
    );
    await fs.writeFile(
      path.join(journal, `project-preference-${key}.json`),
      "{}",
      { mode: 0o600 },
    );
    expect(await update()).toEqual({ ok: true });
    // Anything else is counted, also a name no release ever wrote.
    await fs.mkdir(path.join(journal, "unknown"), { mode: 0o700 });
    expect(await update()).toEqual({
      ok: false,
      code: "UPDATE_TASK_ROUTE_NEEDS_DRAIN",
    });
    expect(stopOwnedClients).toHaveBeenCalledTimes(2);
  });
  it.each<[string, (directory: string) => Promise<unknown>]>([
    ["is over", (directory) => written(directory, aged())],
    [
      "is over and whose record is damaged",
      async (directory) => {
        const task = path.join(directory, "codex-task-journal", key);
        await fs.writeFile(path.join(task, "thread-intent.json"), "{");
        await written(directory, aged());
      },
    ],
  ])(
    "does not hold up an update without a route once its grant %s",
    async (_, prepare) => {
      expect(await drain(null, 1, prepare)).toEqual({
        drained: { ok: true },
        stopped: 1,
      });
    },
  );
  it.each<[string, (directory: string) => Promise<unknown>]>([
    ["was just written", async () => undefined],
    [
      "is almost as old as a grant",
      (directory) => written(directory, aged() + 61_000),
    ],
    [
      "alone is young",
      async (directory) => {
        const task = await written(directory, aged());
        const now = Date.now() / 1_000;
        await fs.utimes(path.join(task, "thread-intent.json"), now, now);
      },
    ],
    [
      "lies in the future",
      (directory) =>
        written(directory, Date.now() + 2 * CODEX_TASK_LIFETIME_MS),
    ],
    [
      "has no time that can be read",
      async (directory) => {
        const task = await written(directory, aged());
        const moved = path.join(directory, "moved");
        await fs.rename(task, moved);
        await fs.symlink(moved, task);
      },
    ],
  ])(
    "asks for a drain without a route while the newest record %s",
    async (_, prepare) => {
      expect(await drain(null, 1, prepare)).toEqual({
        drained: { ok: false, code: "UPDATE_TASK_ROUTE_NEEDS_DRAIN" },
        stopped: 0,
      });
    },
  );
});
