import { randomUUID } from "node:crypto";
import { describe, expect, it, vi } from "vitest";

import type { ProductTask } from "../../../src/modules/chat/contract/product-task";
import { judge, remoteOwner, TestRegistry } from "../../../tests/support/tasks";
import { createTaskLifecycle, type TaskLifecyclePorts } from "./lifecycle";

const task = "0199c0de-0000-7000-8000-00000000c001";

// What a task command knows of a desktop that takes work.
const OPEN = { closed: false, demo: false, pending: false, writable: true };

function productTask(taskId: string): ProductTask {
  return {
    taskId,
    sessionId: taskId,
    turnId: randomUUID(),
    label: "ChatGPT task 1",
    provider: "chatgpt",
    requestedModel: "Account default",
    observedModel: null,
    requestedMode: "Account default",
    observedMode: null,
    hasComputer: false,
    pinned: false,
    lifecycle: "idle",
  };
}

// A named barrier: the gated operation reports that it was reached and then
// waits until the test releases it.
function gate() {
  let reach!: () => void;
  let release!: () => void;
  const reached = new Promise<void>((resolve) => {
    reach = resolve;
  });
  const opened = new Promise<void>((resolve) => {
    release = resolve;
  });
  return {
    reached,
    release,
    pass: async () => {
      reach();
      await opened;
    },
  };
}

// A close of one idle task over steps the test scripts, with what it did.
function closing(over: Partial<TaskLifecyclePorts> = {}) {
  const did: string[] = [];
  let lost = false;
  const lifecycle = createTaskLifecycle({
    steps: judge((taskId) => productTask(taskId)),
    removeTask: async () => {
      did.push("remove");
      return { status: "done", value: null };
    },
    deleteContext: async () => {
      did.push("context");
      return lost ? "failed" : "deleted";
    },
    disposeRoute: () => void did.push("route"),
    ...over,
  });
  return { did, lifecycle, lose: () => (lost = true) };
}

describe("a close over the task registry", () => {
  it("keeps a task's private state when its close could not be saved", async () => {
    const registry = new TestRegistry(5);
    registry.admit(productTask(task));
    const save = vi.fn(async () => undefined);
    const { owner } = remoteOwner({ registry, save });
    const { did, lifecycle } = closing({
      steps: (query) => owner.steps(query),
      removeTask: (taskId) => owner.close(owner.ref(taskId)!),
    });
    // The removal cannot be saved: the task comes back whole, and nothing of
    // its private state was removed ahead of the save.
    save.mockRejectedValueOnce(new Error("disk full"));
    await expect(lifecycle.close(task, OPEN)).resolves.toEqual({
      ok: false,
      code: "TASK_STATE_UNAVAILABLE",
    });
    expect(registry.get(task)).not.toBeNull();
    expect(did).toEqual([]);
    // A save that succeeds removes the private state afterwards.
    await expect(lifecycle.close(task, OPEN)).resolves.toEqual({
      ok: true,
      contextDeletion: "deleted",
    });
    expect(registry.get(task)).toBeNull();
    expect(did).toEqual(["context", "route"]);
  });
});

describe("a close over Go's judgement", () => {
  it("takes the steps in the order Go named them", async () => {
    const h = closing();
    await expect(h.lifecycle.close(task, OPEN)).resolves.toEqual({
      ok: true,
      contextDeletion: "deleted",
    });
    expect(h.did).toEqual(["remove", "context", "route"]);
  });

  it("refuses a second close of the task while the first cleans up, and holds nothing after it", async () => {
    const cleanup = gate();
    const contexts: string[] = [];
    const h = closing({
      deleteContext: async (taskId) => {
        contexts.push(taskId);
        if (contexts.length === 1) await cleanup.pass();
        return "deleted";
      },
    });
    const first = h.lifecycle.close(task, OPEN);
    await cleanup.reached;
    await expect(h.lifecycle.close(task, OPEN)).resolves.toEqual({
      ok: false,
      code: "TASK_OPERATION_IN_PROGRESS",
    });
    // Another task is not held by it.
    await expect(h.lifecycle.close("other", OPEN)).resolves.toMatchObject({
      ok: true,
    });
    cleanup.release();
    await expect(first).resolves.toEqual({
      ok: true,
      contextDeletion: "deleted",
    });
    expect(contexts).toEqual([task, "other"]);
    await expect(h.lifecycle.close(task, OPEN)).resolves.toMatchObject({
      ok: true,
    });
  });

  it("reports the context as kept where the core is lost after the removal", async () => {
    const h = closing({
      removeTask: async () => {
        h.lose();
        return { status: "done", value: null };
      },
    });
    await expect(h.lifecycle.close(task, OPEN)).resolves.toEqual({
      ok: true,
      contextDeletion: "failed",
    });
    expect(h.did).toEqual(["context", "route"]);
  });

  it.each([
    [
      { status: "unknown", code: "TASK_STATE_UNCONFIRMED", seen: null },
      "TASK_OUTCOME_UNKNOWN",
    ],
    [
      { status: "unavailable", code: "TASK_STATE_UNAVAILABLE" },
      "TASK_STATE_UNAVAILABLE",
    ],
    [{ status: "refused", code: "TASK_NOT_FOUND" }, "TASK_NOT_FOUND"],
  ] as const)(
    "stops at a removal that is not proven (%o)",
    async (answer, code) => {
      const h = closing({ removeTask: async () => answer });
      // The second one shows that the first left no close under way.
      for (let time = 0; time < 2; time += 1) {
        await expect(h.lifecycle.close(task, OPEN)).resolves.toEqual({
          ok: false,
          code,
        });
      }
      expect(h.did).toEqual([]);
    },
  );

  it("takes no step where the core is lost before the judgement", async () => {
    const h = closing({
      steps: async () => ({
        status: "unavailable",
        code: "TASK_STATE_UNAVAILABLE",
      }),
    });
    await expect(h.lifecycle.close(task, OPEN)).resolves.toEqual({
      ok: false,
      code: "TASK_STATE_UNAVAILABLE",
    });
    expect(h.did).toEqual([]);
  });

  it.each([
    [["context", "remove", "route"]],
    [["context", "route"]],
    [["route", "remove", "context"]],
  ])(
    "removes nothing private before the removal is done, also over %j",
    async (steps) => {
      const h = closing({
        steps: async () => ({ status: "done", value: steps }),
      });
      await expect(h.lifecycle.close(task, OPEN)).resolves.toEqual({
        ok: false,
        code: "TASK_STATE_UNAVAILABLE",
      });
      expect(h.did).toEqual([]);
    },
  );
});
