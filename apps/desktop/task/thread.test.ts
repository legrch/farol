import { describe, expect, it, vi } from "vitest";
import { assembleTaskThread, type ThreadAssemblyPorts } from "./thread";

// The thread side over fake owners: building it starts nothing, and each
// owner answers through the others.

function fixture(owner: object) {
  const route = { dispose: vi.fn() };
  const deleteContext = vi.fn(async () => "deleted" as const);
  const thread = assembleTaskThread({
    owner: { deleteContext, ...owner },
    liveTaskRoutes: new Map([["task", route]]),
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
});
