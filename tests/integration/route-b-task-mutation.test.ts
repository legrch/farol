import { describe, expect, it } from "vitest";

import type { RouteBConversationSurface } from "../../apps/desktop/runtime/route";
import { createRouteBTaskLifecycle } from "../../apps/desktop/runtime/lifecycle";
import { TaskMutationGate } from "../../apps/desktop/task/gate";
import type { ProductTask } from "../../src/modules/chat/contract/product-task";
import { judge } from "../support/tasks";

// A promise the test settles by hand, so one mutation can be held open across
// another the way two real ones interleave in the main process.
function deferred(): Readonly<{ promise: Promise<void>; settle: () => void }> {
  let settle!: () => void;
  const promise = new Promise<void>((resolve) => {
    settle = resolve;
  });
  return { promise, settle };
}

const surface = {
  dispose: () => undefined,
} as unknown as RouteBConversationSurface;

const threadA = "0199c0de-0000-7000-8000-00000000d001";

// What a task command knows of a desktop that takes work.
const OPEN = { closed: false, demo: false, pending: false, writable: true };

const task = (taskId: string): ProductTask => ({
  taskId,
  sessionId: taskId,
  turnId: "turn",
  label: "Codex task 1",
  provider: "chatgpt",
  requestedModel: null,
  observedModel: null,
  requestedMode: null,
  observedMode: null,
  hasComputer: false,
  pinned: false,
  lifecycle: "idle",
});

/**
 * The lifecycle, wired to the real gate exactly as the thread assembly wires
 * it: a first turn's checks take the gate and hold it until the claimed turn's
 * page opened.
 *
 * `residue` is what those checks await: for a thread that is not yet a live
 * task they remove any Agent-input residue and then delete any retained
 * context, so there are two real filesystem round trips under the held gate.
 */
function compose(
  gate: TaskMutationGate,
  deleteContext = async () => "none" as const,
) {
  const opened: string[] = [];
  const residue = deferred();
  const lifecycle = createRouteBTaskLifecycle({
    owns: () => false,
    existingSurface: () => null,
    holdsTask: () => false,
    beginTurn: () => undefined,
    endTurn: () => undefined,
    writable: () => true,
    steps: judge(() => null),
    holdMutations: () => gate.tryEnter(),
    admissionReady: () => true,
    openTask: async (threadId) => {
      opened.push(threadId);
      return { ok: true as const, surface };
    },
    removeAgentInput: async () => {
      await residue.promise;
    },
    removeTask: async () => ({ status: "done", value: null }),
    deleteContext,
    disposeRoute: () => undefined,
  });
  return { opened, residue, lifecycle };
}

describe("S35-Q1 route B admission and the task mutation gate", () => {
  it("holds the gate from a thread's checks until its claimed page opened", async () => {
    const gate = new TaskMutationGate();
    const { opened, residue, lifecycle } = compose(gate);

    const pending = lifecycle.admit(threadA);
    // A task command — `task.start-agent`, say — finds the gate held while the
    // thread is parked in the residue removal.
    expect(gate.tryEnter()).toBeNull();
    residue.settle();
    const admission = await pending;
    expect(admission.ok).toBe(true);
    expect(gate.tryEnter()).toBeNull();
    if (!admission.ok) return;
    await expect(admission.open({})).resolves.toMatchObject({
      ok: true,
      surface,
    });
    expect(opened).toEqual([threadA]);
    admission.release();
    expect(gate.inFlight()).toBe(false);
  });

  it("frees the gate when a thread's checks fail", async () => {
    const gate = new TaskMutationGate();
    const { residue, lifecycle } = compose(gate, async () => {
      throw new Error("CONTEXT_STORE_UNREADABLE");
    });
    const pending = lifecycle.admit(threadA);
    residue.settle();
    await expect(pending).rejects.toThrow("CONTEXT_STORE_UNREADABLE");
    expect(gate.inFlight()).toBe(false);
  });

  it("refuses a thread that arrives while a task command holds the gate, before anything", async () => {
    const gate = new TaskMutationGate();
    const { opened, lifecycle } = compose(gate);
    const command = gate.tryEnter();
    expect(command).not.toBeNull();

    await expect(lifecycle.admit(threadA)).resolves.toEqual({
      ok: false,
      code: "TASK_ROUTE_BUSY",
    });
    expect(opened).toEqual([]);
    // The task command is still running: nothing but its own handle may free
    // the gate it holds.
    expect(gate.inFlight()).toBe(true);
    command?.release();
    expect(gate.inFlight()).toBe(false);
  });
});

describe("a later turn's admission advances the route's page-turn epoch", () => {
  // An existing task whose route is restored from saved state: nothing marked
  // it Route B at creation, so its admission is the first the route hears.
  function existing() {
    const events: string[] = [];
    const lifecycle = createRouteBTaskLifecycle({
      owns: () => false,
      existingSurface: () => surface,
      holdsTask: () => true,
      beginTurn: (taskId, epoch) =>
        events.push(`begin:${taskId}:${String(epoch)}`),
      endTurn: (taskId) => events.push(`end:${taskId}`),
      writable: () => true,
      steps: judge((taskId) => task(taskId)),
      holdMutations: () => null,
      admissionReady: () => true,
      openTask: async () => ({ ok: false as const, code: "UNUSED" }),
      removeAgentInput: async () => undefined,
      removeTask: async () => ({ status: "done", value: null }),
      deleteContext: async () => "none" as const,
      disposeRoute: () => undefined,
    });
    return { events, lifecycle };
  }

  it("advances under the claimed turn's number, not at the checks, and ends with the turn", async () => {
    const { events, lifecycle } = existing();
    const admission = await lifecycle.admit(threadA);
    expect(events).toEqual([]);
    if (!admission.ok) throw new Error(admission.code);
    const opened = await admission.open({ epoch: 7 });
    expect(events).toEqual([`begin:${threadA}:7`]);
    admission.release();
    if (opened.ok) opened.ended?.();
    expect(events).toEqual([`begin:${threadA}:7`, `end:${threadA}`]);
  });

  it("does not advance for a thread whose task is closing", async () => {
    const { events, lifecycle } = existing();
    // The close claims the thread first; the admission is refused untouched.
    const closing = lifecycle.close(threadA, OPEN);
    await expect(lifecycle.admit(threadA)).resolves.toEqual({
      ok: false,
      code: "TASK_CLOSING",
    });
    expect(events).toEqual([]);
    await closing;
  });
});
