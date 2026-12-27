import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { assembleTaskThread, type ThreadAssemblyPorts } from "./thread";

// The thread side over fake owners: building it starts nothing, and each
// owner answers through the others.

const folders: string[] = [];
afterEach(() =>
  Promise.all(
    folders
      .splice(0)
      .map((folder) => fs.rm(folder, { recursive: true, force: true })),
  ),
);

function fixture(owner: object = {}, agentInputs = "/nonexistent") {
  const route = { dispose: vi.fn() };
  const deleteContext = vi.fn(async () => "deleted" as const);
  const thread = assembleTaskThread({
    owner: { deleteContext, ...owner },
    liveTaskRoutes: new Map([["task", route]]),
    agentInputs: () => agentInputs,
  } as unknown as ThreadAssemblyPorts);
  return { thread, route, deleteContext };
}

describe("task thread assembly", () => {
  it("asks Go to remove a closed task's context, after the removal", async () => {
    const answered = async (value: unknown) => ({ status: "done", value });
    const { thread, route, deleteContext } = fixture({
      ref: () => ({}),
      steps: () => answered(["remove", "context", "route"]),
      close: () => answered(null),
    });

    await expect(
      thread.taskLifecycle.close("task", {
        closed: false,
        demo: false,
        pending: false,
        writable: true,
      }),
    ).resolves.toEqual({
      ok: true,
      contextDeletion: "deleted",
    });
    expect(deleteContext).toHaveBeenCalledExactlyOnceWith("task");
    expect(route.dispose).toHaveBeenCalledOnce();
  });

  it.each([
    ["is proven", "done", null],
    ["is not proven", "unknown", "input"],
    ["is refused", "refused", "input"],
  ])(
    "removes an earlier version's Agent input only where the removal %s",
    async (_name, status, left) => {
      const inputs = await fs.mkdtemp(path.join(os.tmpdir(), "farol-inputs-"));
      folders.push(inputs);
      const digest = createHash("sha256").update("task").digest("hex");
      const file = path.join(inputs, `${digest}.json`);
      await fs.writeFile(file, "input", { mode: 0o600 });
      const { thread } = fixture(
        {
          ref: () => ({}),
          steps: async () => ({
            status: "done",
            value: ["remove", "context", "route"],
          }),
          close: async () => ({
            status,
            value: null,
            code: "TASK_STATE_UNAVAILABLE",
          }),
        },
        inputs,
      );
      await expect(
        thread.taskLifecycle.close("task", {
          closed: false,
          demo: false,
          pending: false,
          writable: true,
        }),
      ).resolves.toMatchObject({ ok: status === "done" });
      expect(await fs.readFile(file, "utf8").catch(() => null)).toBe(left);
    },
  );
});
