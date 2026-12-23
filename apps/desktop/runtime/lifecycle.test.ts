import { randomUUID } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import type {
  ChatGptReadonlyTaskResult,
  ChatGptTaskObserver,
} from "../../../src/apps/desktop/chatgpt/route";
import {
  PrivateProviderTurnJournal,
  type ProviderTurnJournal,
} from "../provider/journal";
import { TaskRegistryBridge } from "../bridge/registry";
import type { Json } from "../bridge/wire";
import { startRouteBRuntime, type RouteBRuntime } from "./route";
import {
  createRouteBTaskLifecycle,
  type RouteBTaskLifecycle,
  type TaskContextDeletion,
} from "./lifecycle";
import { TaskMutationGate } from "../task/gate";
import { behindCloses } from "../task/turns";
import { failure, success } from "../../../src/pkg/kernel/domain/result";
import { testOwner, wrapped, writingOwner } from "../../../tests/support/owner";
import { judge, remoteOwner, TestRegistry } from "../../../tests/support/tasks";
import type { ProductTask } from "../../../src/modules/chat/contract/product-task";

const threadA = "0199c0de-0000-7000-8000-00000000c001";
const threadB = "0199c0de-0000-7000-8000-00000000c002";

// What a task command knows of a desktop that takes work.
const OPEN = { closed: false, demo: false, pending: false, writable: true };

// One task's ChatGPT conversation surface, as the product's route exposes it
// to a Route B turn: it answers, and it can be disposed exactly once.
class TaskSurface {
  readonly prompts: string[] = [];
  disposed = 0;

  async runReadonlyTask(
    prompt: string,
    _attachments: readonly [],
    observer: ChatGptTaskObserver,
  ): Promise<ChatGptReadonlyTaskResult> {
    if (this.disposed > 0) throw new Error("SURFACE_DISPOSED");
    this.prompts.push(prompt);
    const text = `Answer ${this.prompts.length}.`;
    await observer.onTextDelta?.({
      sequence: 1,
      delta: text,
      text,
      observedCharacters: text.length,
    });
    return {
      state: "completed",
      code: null,
      deltaCount: 1,
      observedCharacters: text.length,
      outputText: text,
    };
  }

  dispose(): void {
    this.disposed += 1;
  }
}

function productTask(threadId: string, label: string): ProductTask {
  return {
    taskId: threadId,
    sessionId: threadId,
    turnId: randomUUID(),
    label,
    provider: "chatgpt",
    requestedModel: "Account default",
    observedModel: null,
    requestedMode: "Account default",
    observedMode: null,
    hasComputer: false,
    pinned: false,
    lifecycle: "running",
  };
}

function initialRequest(threadId: string, turnId: string, text: string) {
  return {
    model: "chatgpt",
    stream: true,
    store: false,
    input: [
      {
        type: "message",
        role: "user",
        content: [{ type: "input_text", text }],
      },
    ],
    tools: [],
    client_metadata: {
      session_id: threadId,
      thread_id: threadId,
      turn_id: turnId,
      root_turn_id: turnId,
    },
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
    open: () => reach(),
    wait: () => opened,
  };
}

describe("Route B task lifecycle composed as the product composes it", () => {
  const roots: string[] = [];
  let runtime: RouteBRuntime | null = null;

  afterEach(async () => {
    await runtime?.close();
    runtime = null;
    await Promise.all(
      roots
        .splice(0)
        .map((root) => fs.rm(root, { recursive: true, force: true })),
    );
  });

  async function compose(
    hooks: Readonly<{
      // Stops the durable admission of each request of this thread in turn,
      // one gate per request, until the gates run out.
      admission?: Readonly<{
        threadId: string;
        gates: ReturnType<typeof gate>[];
      }>;
      // Stops a close of this task after it has begun.
      removal?: Readonly<{ taskId: string; gate: ReturnType<typeof gate> }>;
      // Forces the outcome of this task's private context deletions, one
      // outcome per deletion, until the outcomes run out.
      contextDeletion?: Readonly<{
        taskId: string;
        outcomes: TaskContextDeletion[];
      }>;
      // Refuses the claim of a turn, as Go does while a live promotion holds
      // the cross-process lease.
      claimRefused?: () => boolean;
      // Stops Go's judgement of a close.
      judgement?: ReturnType<typeof gate>;
    }> = {},
  ) {
    const root = await fs.realpath(
      await fs.mkdtemp(path.join(os.tmpdir(), "farol-task-lifecycle-")),
    );
    roots.push(root);
    // The tasks whose private context is stored.
    const contexts = new Set<string>();
    const registry = new TestRegistry(5);
    const routes = new Map<string, TaskSurface>();
    const persist = vi.fn(async () => undefined);
    const { owner } = remoteOwner({ registry, save: persist });
    const agentInputRemovals: string[] = [];
    const gates = new TaskMutationGate();
    // The claim of a first turn admits the task; here the registry takes it
    // as the turn's page is opened.
    const openTask = vi.fn(async (threadId: string) => {
      const admitted = registry.admit(
        productTask(threadId, `Codex task ${routes.size + 1}`),
      );
      if (admitted.status !== "admitted") {
        return { ok: false as const, code: "TASK_CAPACITY_REACHED" };
      }
      const surface = new TaskSurface();
      routes.set(threadId, surface);
      return { ok: true as const, surface };
    });
    const journal = new PrivateProviderTurnJournal({
      root: path.join(root, "provider-turns"),
    });
    const gatedJournal: ProviderTurnJournal = {
      admit: async (key, intentSha256) => {
        const next =
          hooks.admission && key.includes(hooks.admission.threadId)
            ? hooks.admission.gates.shift()
            : undefined;
        if (next) {
          next.open();
          await next.wait();
        }
        return journal.admit(key, intentSha256);
      },
      release: (key) => journal.release(key),
    };
    let route: RouteBRuntime | null = null;
    const lifecycle: RouteBTaskLifecycle = createRouteBTaskLifecycle({
      owns: (taskId) => route?.owns(taskId) ?? false,
      existingSurface: (taskId) => routes.get(taskId) ?? null,
      holdsTask: (taskId) => owner.ref(taskId) !== null,
      beginTurn: () => undefined,
      endTurn: () => undefined,
      writable: () => true,
      steps: async (query) => {
        if (query.command === "close" && hooks.judgement) {
          hooks.judgement.open();
          await hooks.judgement.wait();
        }
        return owner.steps(query);
      },
      holdMutations: () => gates.tryEnter(),
      admissionReady: () => true,
      openTask,
      removeAgentInput: async (taskId) => {
        // The gate pauses a close inside its cleanup; the residue removal
        // an admission performs passes through.
        if (
          hooks.removal &&
          hooks.removal.taskId === taskId &&
          lifecycle.closing(taskId)
        ) {
          hooks.removal.gate.open();
          await hooks.removal.gate.wait();
        }
        agentInputRemovals.push(taskId);
      },
      // The removal and its save are the local owner's, over this registry.
      removeTask: (taskId) => {
        const task = owner.ref(taskId);
        return task
          ? owner.close(task)
          : Promise.resolve({ status: "refused", code: "TASK_NOT_FOUND" });
      },
      deleteContext: async (taskId) => {
        const forced =
          hooks.contextDeletion?.taskId === taskId
            ? hooks.contextDeletion.outcomes.shift()
            : undefined;
        if (forced) return forced;
        contexts.delete(taskId);
        return "deleted";
      },
      disposeRoute: (taskId) => {
        const surface = routes.get(taskId);
        routes.delete(taskId);
        surface?.dispose();
      },
    });
    const decided = wrapped(
      testOwner(root, gatedJournal),
      async (method, question, args) => {
        if (method !== "claim" || !hooks.claimRefused?.()) {
          return question(...args);
        }
        await decided.settle(args[0] as number, {
          state: "not_submitted",
          code: "TASK_ROUTE_UNAVAILABLE",
          matches: false,
        });
        return { kind: "refused", code: "TASK_ROUTE_UNAVAILABLE" };
      },
    );
    // No compaction happens here: every turn starts under first-turn rules,
    // and the checkpoint a turn would carry is never read.
    const compact = vi.fn(async () =>
      failure("FAROL_COMPACTION_STATE_FAILED" as const),
    );
    const prepareTurn = vi.fn(async () => success({ trustedContext: null }));
    // Resolves as the next request or summary reaches the turn owner.
    let arrived = (): void => {};
    const arrival = () =>
      new Promise<void>((resolve) => {
        arrived = resolve;
      });
    // As the product composes it: a request first waits for a close under way.
    const behind = behindCloses(
      writingOwner(decided, {
        claimed: (threadId) => {
          registry.setLifecycle(threadId, "running");
        },
        ended: (threadId, result) => {
          registry.setLifecycle(
            threadId,
            result === "completed" ? "idle" : result,
          );
        },
      }),
      (threadId) => lifecycle.closeUnderWay(threadId),
    );
    route = await startRouteBRuntime({
      ready: () => true,
      surfaces: lifecycle,
      owner: wrapped(behind, (method, question, args) => {
        if (method === "receive" || method === "summarize") arrived();
        return question(...args);
      }),
      compaction: { compact, prepareTurn },
    });
    // A turn that reaches no page: its admission and, if it opens, its page.
    const turn = async (threadId: string) => {
      const admission = await lifecycle.admit(threadId);
      if (!admission.ok) return admission;
      try {
        return await admission.open({});
      } finally {
        admission.release();
      }
    };
    runtime = route;
    return {
      contexts,
      registry,
      routes,
      openTask,
      lifecycle,
      turn,
      route,
      persist,
      agentInputRemovals,
      compact,
      prepareTurn,
      gates,
      arrival,
    };
  }

  function post(route: RouteBRuntime, body: unknown, endpoint = "responses") {
    return fetch(`${route.endpoint.baseUrl}/${endpoint}`, {
      method: "POST",
      headers: {
        authorization: `Bearer ${route.endpoint.token}`,
        "content-type": "application/json",
      },
      body: JSON.stringify(body),
    });
  }

  it("HR-007 keeps a task owned from its turn's preparation through durable admission, so a close waits and nothing is resurrected", async () => {
    const firstAdmission = gate();
    const admission = gate();
    const { contexts, registry, routes, openTask, lifecycle, route } =
      await compose({
        admission: { threadId: threadA, gates: [firstAdmission, admission] },
      });

    // A first turn admits the task; its gate is released at once.
    const first = post(route, initialRequest(threadA, "turn-a-1", "Start A."));
    await firstAdmission.reached;
    firstAdmission.release();
    expect(await (await first).text()).toContain("response.completed");
    expect(openTask).toHaveBeenCalledTimes(1);
    const surfaceA = routes.get(threadA)!;
    contexts.add(threadA);

    // The next turn of A is prepared and waits in durable admission.
    const second = post(
      route,
      initialRequest(threadA, "turn-a-2", "Continue A."),
    );
    await admission.reached;
    expect(route.owns(threadA)).toBe(true);

    // Closing A now must wait: its thread is between preparation and its
    // conversation run, not idle.
    await expect(lifecycle.close(threadA, OPEN)).resolves.toEqual({
      ok: false,
      code: "TASK_OPERATION_IN_PROGRESS",
    });
    expect(registry.get(threadA)).not.toBeNull();
    expect(surfaceA.disposed).toBe(0);

    // A neighbour is not held by A.
    const neighbour = await post(
      route,
      initialRequest(threadB, "turn-b-1", "Work on B."),
    );
    expect(await neighbour.text()).toContain("response.completed");
    expect(openTask).toHaveBeenCalledTimes(2);

    admission.release();
    expect(await (await second).text()).toContain("response.completed");
    expect(surfaceA.prompts).toHaveLength(2);
    expect(surfaceA.prompts[1]).toContain("Continue A.");
    // The turn ran on the task's own surface; no second admission of A.
    expect(openTask).toHaveBeenCalledTimes(2);
    await vi.waitFor(() => expect(route.owns(threadA)).toBe(false));

    // Once the turn settled, the close succeeds and removes everything once.
    await expect(lifecycle.close(threadA, OPEN)).resolves.toEqual({
      ok: true,
      contextDeletion: "deleted",
      agentInput: "removed",
    });
    expect(registry.get(threadA)).toBeNull();
    expect(registry.get(threadB)).not.toBeNull();
    expect(contexts.has(threadA)).toBe(false);
    expect(routes.has(threadA)).toBe(false);
    expect(surfaceA.disposed).toBe(1);
    expect(lifecycle.closing(threadA)).toBe(false);
  });

  it("S35-03 a later turn whose claim is refused reaches no page and leaves its task idle, and the next one runs", async () => {
    let refused = false;
    const { registry, routes, openTask, route } = await compose({
      claimRefused: () => refused,
    });
    const first = await post(
      route,
      initialRequest(threadA, "turn-a-1", "Start A."),
    );
    expect(await first.text()).toContain("response.completed");
    const surfaceA = routes.get(threadA)!;
    await vi.waitFor(() => expect(route.owns(threadA)).toBe(false));
    expect(registry.get(threadA)?.lifecycle).toBe("idle");

    // A live promotion holds the lease: the later turn is refused before
    // anything reaches the conversation, and the task stays idle.
    refused = true;
    const second = await post(
      route,
      initialRequest(threadA, "turn-a-2", "Continue A."),
    );
    const refusedText = await second.text();
    expect(refusedText).toContain("TASK_ROUTE_UNAVAILABLE");
    expect(refusedText).not.toContain("response.completed");
    expect(surfaceA.prompts).toHaveLength(1);
    expect(registry.get(threadA)?.lifecycle).toBe("idle");
    expect(openTask).toHaveBeenCalledTimes(1);
    await vi.waitFor(() => expect(route.owns(threadA)).toBe(false));

    // Released: the same thread's next turn runs on its own surface.
    refused = false;
    const third = await post(
      route,
      initialRequest(threadA, "turn-a-3", "Continue A again."),
    );
    expect(await third.text()).toContain("response.completed");
    expect(surfaceA.prompts).toHaveLength(2);
    expect(openTask).toHaveBeenCalledTimes(1);
  });

  it("holds the task mutation from a first turn's checks until its page opened", async () => {
    const { lifecycle } = await compose();
    const first = await lifecycle.admit(threadA);
    expect(first.ok).toBe(true);
    await expect(lifecycle.admit(threadB)).resolves.toEqual({
      ok: false,
      code: "TASK_ROUTE_BUSY",
    });
    if (first.ok) first.release();
    const second = await lifecycle.admit(threadB);
    expect(second.ok).toBe(true);
    if (second.ok) second.release();
    // A refused first turn holds nothing.
    await expect(lifecycle.admit("x".repeat(121))).resolves.toEqual({
      ok: false,
      code: "TASK_IDENTITY_INVALID",
    });
    expect((await lifecycle.admit(threadA)).ok).toBe(true);
  });

  it("HR-007 refuses a turn on a task whose close has begun, and disposes that surface only after the refusal", async () => {
    const removal = gate();
    const { registry, routes, openTask, lifecycle, route } = await compose({
      removal: { taskId: threadA, gate: removal },
    });
    const first = await post(
      route,
      initialRequest(threadA, "turn-a-1", "Start A."),
    );
    expect(await first.text()).toContain("response.completed");
    const surfaceA = routes.get(threadA)!;

    // The close wins ownership and pauses inside its asynchronous cleanup.
    const closing = lifecycle.close(threadA, OPEN);
    await removal.reached;
    expect(lifecycle.closing(threadA)).toBe(true);

    // A turn arriving now is refused before anything reaches the surface
    // that is about to be disposed; a second close is refused too.
    const during = await post(
      route,
      initialRequest(threadA, "turn-a-2", "Continue A."),
    );
    const stream = await during.text();
    expect(stream).toContain("TASK_CLOSING");
    expect(stream).not.toContain("response.completed");
    expect(surfaceA.prompts).toHaveLength(1);
    expect(openTask).toHaveBeenCalledTimes(1);
    await expect(lifecycle.close(threadA, OPEN)).resolves.toEqual({
      ok: false,
      code: "TASK_OPERATION_IN_PROGRESS",
    });

    removal.release();
    await expect(closing).resolves.toEqual({
      ok: true,
      contextDeletion: "deleted",
      agentInput: "removed",
    });
    expect(registry.get(threadA)).toBeNull();
    expect(surfaceA.disposed).toBe(1);
    expect(lifecycle.closing(threadA)).toBe(false);

    // The refused turn was released before submission: repeated after the
    // close, it is a first turn again and admits a new task on a new surface.
    const repeated = await post(
      route,
      initialRequest(threadA, "turn-a-2", "Continue A."),
    );
    expect(await repeated.text()).toContain("response.completed");
    expect(openTask).toHaveBeenCalledTimes(2);
    expect(surfaceA.prompts).toHaveLength(1);
    expect(routes.get(threadA)!.prompts).toEqual(["Continue A."]);
  });
  it("reads nothing and asks no page for a request that arrived while a close was judged and went on", async () => {
    const judgement = gate();
    // The journal holds the second request until the close has ended.
    const passed = gate();
    const slow = gate();
    passed.release();
    const h = await compose({
      judgement,
      admission: { threadId: threadA, gates: [passed, slow] },
    });
    const first = await post(
      h.route,
      initialRequest(threadA, "turn-a-1", "Start A."),
    );
    expect(await first.text()).toContain("response.completed");
    const surfaceA = h.routes.get(threadA)!;
    h.prepareTurn.mockClear();

    const closing = h.lifecycle.close(threadA, OPEN);
    await judgement.reached;
    const reached = h.arrival();
    const late = post(
      h.route,
      initialRequest(threadA, "turn-a-2", "Continue A."),
    );
    await reached;
    judgement.release();
    await expect(closing).resolves.toMatchObject({ ok: true });
    slow.release();

    const stream = await (await late).text();
    expect(stream).toContain("response.failed");
    expect(stream).toContain("TASK_CLOSING");
    // Nothing was read, held or recorded for it, and no page was asked.
    expect(h.prepareTurn).not.toHaveBeenCalled();
    expect(h.openTask).toHaveBeenCalledTimes(1);
    expect(surfaceA.prompts).toHaveLength(1);
    expect(h.route.owns(threadA)).toBe(false);
    expect(h.registry.get(threadA)).toBeNull();
    // It left no record: repeated, it is a first turn on a new page.
    const repeated = await post(
      h.route,
      initialRequest(threadA, "turn-a-2", "Continue A."),
    );
    expect(await repeated.text()).toContain("response.completed");
    expect(h.openTask).toHaveBeenCalledTimes(2);
  });

  it("lets a request that arrived while a close was judged go on where Go refused it, also a first turn", async () => {
    const judgement = gate();
    const h = await compose({ judgement });
    // A close of a task Farol does not have, under the command's mutation.
    const command = h.gates.tryEnter()!;
    const refused = h.lifecycle.close(threadA, OPEN);
    await judgement.reached;
    const reached = h.arrival();
    const first = post(
      h.route,
      initialRequest(threadA, "turn-a-1", "Start A."),
    );
    await reached;
    judgement.release();
    await expect(refused).resolves.toEqual({
      ok: false,
      code: "TASK_NOT_FOUND",
    });
    command.release();
    expect(await (await first).text()).toContain("response.completed");
    expect(h.openTask).toHaveBeenCalledTimes(1);
  });

  it("starts no summary for a thread whose close was judged and went on", async () => {
    const judgement = gate();
    const h = await compose({ judgement });
    const first = await post(
      h.route,
      initialRequest(threadA, "turn-a-1", "Start A."),
    );
    expect(await first.text()).toContain("response.completed");
    const summary = {
      model: "chatgpt",
      input: [],
      client_metadata: { thread_id: threadA },
    };

    const closing = h.lifecycle.close(threadA, OPEN);
    await judgement.reached;
    const reached = h.arrival();
    const late = post(h.route, summary, "responses/compact");
    await reached;
    judgement.release();
    await expect(closing).resolves.toMatchObject({ ok: true });

    const answer = await late;
    expect(answer.status).toBe(422);
    await expect(answer.json()).resolves.toEqual({
      error: { code: "TASK_CLOSING" },
    });
    expect(h.compact).not.toHaveBeenCalled();
    // With the close over, a summary is taken again.
    await (await post(h.route, summary, "responses/compact")).text();
    expect(h.compact).toHaveBeenCalledTimes(1);
  });

  it("never re-admits a thread onto the private context a failed close left behind", async () => {
    const threadX = `thread-${randomUUID()}`;
    // Outcomes, in order: the clean start of a new thread, the close whose
    // deletion fails, the residue that still cannot be deleted, and finally a
    // deletion that succeeds.
    const { registry, openTask, lifecycle, turn } = await compose({
      contextDeletion: {
        taskId: threadX,
        outcomes: ["none", "failed", "failed", "deleted"],
      },
    });
    const first = await turn(threadX);
    expect(first.ok).toBe(true);
    expect(openTask).toHaveBeenCalledTimes(1);
    // The close reports the failed deletion instead of an unqualified success.
    await expect(lifecycle.close(threadX, OPEN)).resolves.toEqual({
      ok: true,
      contextDeletion: "failed",
      agentInput: "removed",
    });
    expect(registry.get(threadX)).toBeNull();
    // The same thread returns while its old context is still on disk: it is
    // refused, never attached to the context the owner closed.
    await expect(turn(threadX)).resolves.toEqual({
      ok: false,
      code: "TASK_CONTEXT_RESIDUE",
    });
    expect(openTask).toHaveBeenCalledTimes(1);
    // Once the residue is gone the thread starts again from nothing.
    const again = await turn(threadX);
    expect(again.ok).toBe(true);
    expect(openTask).toHaveBeenCalledTimes(2);
  });
  it("keeps a task's Agent input when its close could not be saved", async () => {
    const threadY = `thread-${randomUUID()}`;
    const { registry, openTask, lifecycle, turn, persist, agentInputRemovals } =
      await compose({});
    expect((await turn(threadY)).ok).toBe(true);
    expect(openTask).toHaveBeenCalledTimes(1);
    const removalsBefore = agentInputRemovals.filter(
      (id) => id === threadY,
    ).length;
    // The removal cannot be saved: the task comes back whole, and nothing of
    // its private state was removed ahead of the save.
    persist.mockRejectedValueOnce(new Error("disk full"));
    await expect(lifecycle.close(threadY, OPEN)).resolves.toEqual({
      ok: false,
      code: "TASK_STATE_UNAVAILABLE",
    });
    expect(registry.get(threadY)).not.toBeNull();
    expect(agentInputRemovals.filter((id) => id === threadY).length).toBe(
      removalsBefore,
    );
    // A save that succeeds removes the private state afterwards.
    await expect(lifecycle.close(threadY, OPEN)).resolves.toEqual({
      ok: true,
      contextDeletion: "deleted",
      agentInput: "removed",
    });
    expect(agentInputRemovals.filter((id) => id === threadY).length).toBe(
      removalsBefore + 1,
    );
  });
});

describe("a first turn whose page cannot be opened", () => {
  // The route advances its epoch before the step that threw.
  it("leaves the route waiting for no turn", async () => {
    const ended: string[] = [];
    const lifecycle = createRouteBTaskLifecycle({
      existingSurface: () => null,
      writable: () => true,
      steps: async () => ({ status: "done", value: ["open"] }),
      holdMutations: () => ({ release: () => undefined }),
      admissionReady: () => true,
      openTask: async () => {
        throw new Error("TASK_STORE_FAILED");
      },
      endTurn: (taskId: string) => void ended.push(taskId),
    } as unknown as Parameters<typeof createRouteBTaskLifecycle>[0]);
    const admission = await lifecycle.admit("thread");
    if (!admission.ok) throw new Error(admission.code);

    await expect(admission.open({ kind: "claimed" } as never)).rejects.toThrow(
      "TASK_STORE_FAILED",
    );
    expect(ended).toEqual(["thread"]);
  });
});

describe("a close over Go's judgement", () => {
  // A close of one idle task over steps the test scripts, with what it did.
  function closing(
    over: Partial<Parameters<typeof createRouteBTaskLifecycle>[0]> = {},
  ) {
    const did: string[] = [];
    let lost = false;
    const lifecycle = createRouteBTaskLifecycle({
      owns: () => false,
      existingSurface: () => null,
      holdsTask: () => false,
      beginTurn: () => undefined,
      endTurn: () => undefined,
      writable: () => true,
      steps: judge((taskId) => productTask(taskId, "Codex task 1")),
      holdMutations: () => ({ release: () => undefined }),
      admissionReady: () => true,
      openTask: async () => ({ ok: false, code: "UNUSED" }),
      removeAgentInput: async () => void did.push("input"),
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

  it("takes the steps in the order Go named them", async () => {
    const h = closing();
    await expect(h.lifecycle.close(threadA, OPEN)).resolves.toEqual({
      ok: true,
      contextDeletion: "deleted",
      agentInput: "removed",
    });
    expect(h.did).toEqual(["remove", "input", "context", "route"]);
  });

  it("reports the context as kept where the core is lost after the removal", async () => {
    const h = closing({
      removeTask: async () => {
        h.lose();
        return { status: "done", value: null };
      },
    });
    await expect(h.lifecycle.close(threadA, OPEN)).resolves.toEqual({
      ok: true,
      contextDeletion: "failed",
      agentInput: "removed",
    });
    expect(h.did).toEqual(["input", "context", "route"]);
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
      await expect(h.lifecycle.close(threadA, OPEN)).resolves.toEqual({
        ok: false,
        code,
      });
      expect(h.did).toEqual([]);
      expect(h.lifecycle.closing(threadA)).toBe(false);
    },
  );

  it("takes no step where the core is lost before the judgement", async () => {
    const h = closing({
      steps: async () => ({
        status: "unavailable",
        code: "TASK_STATE_UNAVAILABLE",
      }),
    });
    await expect(h.lifecycle.close(threadA, OPEN)).resolves.toEqual({
      ok: false,
      code: "TASK_STATE_UNAVAILABLE",
    });
    await expect(h.lifecycle.admit(threadA)).resolves.toEqual({
      ok: false,
      code: "TASK_STATE_UNAVAILABLE",
    });
    expect(h.did).toEqual([]);
    expect(h.lifecycle.closing(threadA)).toBe(false);
  });

  it.each([
    [["input", "context", "remove", "route"]],
    [["context", "route"]],
    [["route", "remove", "input", "context"]],
  ])(
    "removes nothing private before the removal is done, also over %j",
    async (steps) => {
      const h = closing({
        steps: async () => ({ status: "done", value: steps }),
      });
      await expect(h.lifecycle.close(threadA, OPEN)).resolves.toEqual({
        ok: false,
        code: "TASK_STATE_UNAVAILABLE",
      });
      expect(h.did).toEqual([]);
    },
  );

  it("tells a request of a close under way whether it goes on", async () => {
    const removal = gate();
    const h = closing({
      removeTask: async () => {
        removal.open();
        await removal.wait();
        return { status: "done", value: null };
      },
    });
    expect(h.lifecycle.closeUnderWay(threadA)).toBeNull();
    const refused = h.lifecycle.close(threadA, { ...OPEN, pending: true });
    await expect(h.lifecycle.closeUnderWay(threadA)).resolves.toBe(false);
    await refused;
    expect(h.lifecycle.closeUnderWay(threadA)).toBeNull();
    const closed = h.lifecycle.close(threadA, OPEN);
    await expect(h.lifecycle.closeUnderWay(threadA)).resolves.toBe(true);
    // Also once Go has judged it and its steps run.
    await removal.reached;
    await expect(h.lifecycle.closeUnderWay(threadA)).resolves.toBe(true);
    removal.release();
    await closed;
    expect(h.lifecycle.closeUnderWay(threadA)).toBeNull();
  });
});

describe("a first turn over an answer that contradicts the desktop", () => {
  const clean = ["input", "context", "open"];
  // The lifecycle over the real client of the registry, which holds a task of
  // the thread and whose core answers `steps` with this.
  async function over(
    steps: readonly string[],
    ports: Partial<Parameters<typeof createRouteBTaskLifecycle>[0]> = {},
  ) {
    const context = { profileId: "profile", backendGeneration: "1" };
    const answers: Record<string, unknown> = {
      "task.registry.open": {
        revision: "1",
        tasks: [
          {
            taskId: threadA,
            sessionId: threadA,
            turnId: "turn",
            label: "Codex task 1",
            hasComputer: false,
            pinned: false,
            lifecycle: "idle",
            turnInFlight: false,
          },
        ],
      },
      "task.registry.steps": { steps: [...steps] },
    };
    const bridge = new TaskRegistryBridge({
      verifiedContext: context,
      request: async (method, _body, options = {}) => ({
        status: "ok",
        requestId: options.id!,
        context,
        ...(options.operationId === undefined
          ? {}
          : { operationId: options.operationId }),
        data: answers[method] as Json,
      }),
    });
    await bridge.open();
    const before = bridge.state;
    const did: string[] = [];
    const lifecycle = createRouteBTaskLifecycle({
      owns: () => false,
      existingSurface: () => null,
      holdsTask: (taskId) => bridge.ref(taskId) !== null,
      beginTurn: () => void did.push("begin"),
      endTurn: () => undefined,
      writable: () => true,
      steps: (query) => bridge.steps(query),
      holdMutations: () => ({ release: () => undefined }),
      admissionReady: () => true,
      openTask: async () => {
        did.push("open");
        return { ok: false, code: "UNUSED" };
      },
      removeAgentInput: async () => void did.push("input"),
      removeTask: async () => ({ status: "done", value: null }),
      deleteContext: async () => {
        did.push("context");
        return "deleted";
      },
      disposeRoute: () => void did.push("route"),
      ...ports,
    });
    return { bridge, before, did, lifecycle };
  }
  const surface = { runReadonlyTask: async () => new Promise<never>(() => {}) };

  it.each([
    ["over its open page", { existingSurface: () => surface }],
    ["of a task it holds", {}],
  ] as const)(
    "takes no step of a clean-up answered %s",
    async (_name, ports) => {
      const h = await over(clean, ports);
      await expect(h.lifecycle.admit(threadA)).resolves.toEqual({
        ok: false,
        code: "TASK_STATE_UNAVAILABLE",
      });
      expect(h.did).toEqual([]);
      expect(h.bridge.state).toEqual(h.before);
    },
  );

  // And where the answer had passed the client: the lifecycle looks again.
  it.each([
    ["over its open page", { existingSurface: () => surface }],
    ["without the mutation", { holdMutations: () => null }],
    ["of a task the registry holds", { holdsTask: () => true }],
  ] as const)("clears nothing %s", async (_name, ports) => {
    const h = await over(clean, {
      holdsTask: () => false,
      steps: async () => ({ status: "done", value: clean }),
      ...ports,
    });
    await expect(h.lifecycle.admit(threadA)).resolves.toEqual({
      ok: false,
      code: "TASK_STATE_UNAVAILABLE",
    });
    expect(h.did).toEqual([]);
  });
});
