import { afterEach, describe, expect, it } from "vitest";

import { LiveTaskRegistry } from "../../src/apps/desktop/live-task-registry";
import { createPromotionFence } from "../../apps/desktop/host/fence";
import type {
  ProductTask,
  ProductTaskAgent,
} from "../../src/modules/chat/contract/product-task";
import {
  holdLeaseInAnotherProcess,
  racingLeaseGuard,
  releaseLeaseFixtures,
  stealLease,
  userData,
} from "../support/lease";

// S35-H1-1. One entry check is not a fence: `withPromotionLease` used to
// verify the hold once and then run the whole critical phase, so a lease
// deleted and re-created after that check (a second acquirer then locks the
// NEW inode, and two holders exist) was written straight through. Every
// durable write now takes its own fence.
//
// The adversary here is real on both sides: a real lease file on a real
// private state directory, and a real second process — the same
// `fixtures/promotion-lease-child.mjs` in `hold` mode that
// `update/lease.test.ts` uses — holding the replacement inode. The only
// fixture is the instant at which it strikes: `racingLeaseGuard` fires it
// once, after the entry check has already passed and before the durable
// write's own fence, which is exactly the gap the old code left open.

afterEach(releaseLeaseFixtures);

/**
 * The agent mark `main.ts` hands `startAgentDurable`, with the same
 * `not_applicable` delivery and enforcement a fresh native Agent start
 * carries.
 */
function agentMark(): ProductTaskAgent {
  return {
    assignmentBindingSha256: "a".repeat(64),
    phase: "running",
    workspaceId: "workspace-a",
    parentDelivery: "not_applicable",
    workspaceEnforcement: "not_applicable",
    resultAvailable: false,
  };
}

function fixtureTask(overrides: Partial<ProductTask> = {}): ProductTask {
  return {
    taskId: "task-a",
    sessionId: "task-a",
    turnId: "turn-a",
    label: "Task",
    provider: "chatgpt",
    requestedModel: null,
    observedModel: null,
    requestedMode: null,
    observedMode: null,
    hasComputer: false,
    pinned: false,
    lifecycle: "idle",
    ...overrides,
  } as ProductTask;
}

describe("promotion lease: every durable write is fenced, not only the entry", () => {
  it("S35-H1-1 admitDurable refuses with promotion_pending and persists nothing when the lease is stolen between the entry check and the durable write", async () => {
    const root = await userData();
    const persisted: string[] = [];
    const guard = racingLeaseGuard(root, () => stealLease(root));
    const registry = new LiveTaskRegistry(5, createPromotionFence(guard));

    await expect(
      registry.admitDurable(fixtureTask(), async () => {
        persisted.push("task-a");
      }),
    ).resolves.toEqual({ status: "promotion_pending" });

    // The write never happened, and the in-memory admission was rolled back
    // with it: nothing anywhere claims this task was admitted.
    expect(persisted).toEqual([]);
    expect(registry.get("task-a")).toBeNull();
    expect(registry.snapshot().tasks).toEqual([]);
    // Two checks: the entry one (which passed) and the fence immediately
    // before the durable write (which refused).
    expect(guard.verifies()).toBe(2);
  });

  it("S35-H1-1 control: the same admission persists and is admitted when nobody steals the lease", async () => {
    const root = await userData();
    const persisted: string[] = [];
    const guard = racingLeaseGuard(root, null);
    const registry = new LiveTaskRegistry(5, createPromotionFence(guard));

    await expect(
      registry.admitDurable(fixtureTask(), async () => {
        persisted.push("task-a");
      }),
    ).resolves.toMatchObject({ status: "admitted" });

    expect(persisted).toEqual(["task-a"]);
    expect(registry.get("task-a")?.taskId).toBe("task-a");
    expect(guard.verifies()).toBe(2);
  });

  // The native Agent start in `main.ts` (`case "task.agent-start"`): the
  // same `withPromotionLease` call, whose durable write is
  // `persistLiveTaskState()` after `setAgent`. Composed here with the real
  // registry and the real lease; only the persist is the test's own.
  // S35-TA-1: this used to restate `main.ts`'s native-Agent body inline —
  // `setAgent`, `await fence()`, the catch and the rollback all written out
  // in the test — and then assert on the copy, with a comment ("`main.ts`
  // maps this to TASK_ROUTE_UNAVAILABLE") standing in for the production
  // mapping. Deleting `await fence()` from `main.ts` left it green. The
  // body now lives in `LiveTaskRegistry.startAgentDurable`, which is what
  // `main.ts` calls and what these tests call.
  it("S35-TA-1 a native Agent start under a stolen lease refuses with TASK_ROUTE_UNAVAILABLE, rolls the agent mark back, never persists and compensates the Agent input", async () => {
    const root = await userData();
    const persisted: number[] = [];
    const rollbacks: number[] = [];
    const guard = racingLeaseGuard(root, () => stealLease(root));
    const registry = new LiveTaskRegistry(5, createPromotionFence(guard));
    expect(registry.admit(fixtureTask()).status).toBe("admitted");

    const outcome = await registry.startAgentDurable(
      "task-a",
      agentMark(),
      async () => {
        persisted.push(registry.snapshot().revision);
      },
      async () => {
        rollbacks.push(1);
      },
    );

    expect(outcome).toEqual({ ok: false, code: "TASK_ROUTE_UNAVAILABLE" });
    expect(persisted).toEqual([]);
    expect(registry.get("task-a")?.agent ?? null).toBeNull();
    expect(rollbacks).toEqual([1]);
  });

  it("S35-TA-1 control: the same native Agent start persists and reports ok when nobody steals the lease", async () => {
    const root = await userData();
    const persisted: number[] = [];
    const rollbacks: number[] = [];
    const registry = new LiveTaskRegistry(
      5,
      createPromotionFence(racingLeaseGuard(root, null)),
    );
    expect(registry.admit(fixtureTask()).status).toBe("admitted");

    const outcome = await registry.startAgentDurable(
      "task-a",
      agentMark(),
      async () => {
        persisted.push(registry.snapshot().revision);
      },
      async () => {
        rollbacks.push(1);
      },
    );

    expect(outcome).toEqual({ ok: true });
    expect(persisted).toHaveLength(1);
    expect(registry.get("task-a")?.agent?.phase).toBe("running");
    expect(rollbacks).toEqual([]);
  });

  it("S35-TA-1 a native Agent start while a live promotion already holds the lease refuses before anything is mutated", async () => {
    const root = await userData();
    const persisted: number[] = [];
    const registry = new LiveTaskRegistry(
      5,
      createPromotionFence(racingLeaseGuard(root, null)),
    );
    expect(registry.admit(fixtureTask()).status).toBe("admitted");
    await holdLeaseInAnotherProcess(root);

    const outcome = await registry.startAgentDurable(
      "task-a",
      agentMark(),
      async () => {
        persisted.push(registry.snapshot().revision);
      },
      async () => undefined,
    );

    expect(outcome).toEqual({ ok: false, code: "TASK_ROUTE_UNAVAILABLE" });
    expect(persisted).toEqual([]);
    expect(registry.get("task-a")?.agent ?? null).toBeNull();
  });

  it("S35-TA-1 a native Agent start on a task the registry does not know refuses with TASK_NOT_FOUND and compensates nothing", async () => {
    const root = await userData();
    const persisted: number[] = [];
    const rollbacks: number[] = [];
    const registry = new LiveTaskRegistry(
      5,
      createPromotionFence(racingLeaseGuard(root, null)),
    );

    const outcome = await registry.startAgentDurable(
      "task-missing",
      agentMark(),
      async () => {
        persisted.push(1);
      },
      async () => {
        rollbacks.push(1);
      },
    );

    expect(outcome).toEqual({ ok: false, code: "TASK_NOT_FOUND" });
    expect(persisted).toEqual([]);
    expect(rollbacks).toEqual([]);
  });

  it("S35-TA-1 a native Agent start whose durable write fails for an ordinary reason refuses with TASK_STATE_UNAVAILABLE, rolls back and compensates once", async () => {
    const root = await userData();
    const rollbacks: number[] = [];
    const registry = new LiveTaskRegistry(
      5,
      createPromotionFence(racingLeaseGuard(root, null)),
    );
    expect(registry.admit(fixtureTask()).status).toBe("admitted");

    const outcome = await registry.startAgentDurable(
      "task-a",
      agentMark(),
      async () => {
        throw new Error("ENOSPC");
      },
      async () => {
        rollbacks.push(1);
      },
    );

    expect(outcome).toEqual({ ok: false, code: "TASK_STATE_UNAVAILABLE" });
    expect(registry.get("task-a")?.agent ?? null).toBeNull();
    expect(rollbacks).toEqual([1]);
  });

  // The later turn of an existing task. Same reason as the Agent start
  // above: `markLiveTaskRunningDurable` in `main.ts` was a body no test
  // could load, and the only coverage was a harness that rebuilt "the
  // running mark, then the fence, then the persist" itself.
  it("S35-TA-1 a later turn's running mark under a stolen lease refuses the turn, rolls the lifecycle back and never persists", async () => {
    const root = await userData();
    const persisted: number[] = [];
    const publishes: string[] = [];
    const failures: number[] = [];
    const guard = racingLeaseGuard(root, () => stealLease(root));
    const registry = new LiveTaskRegistry(5, createPromotionFence(guard));
    expect(registry.admit(fixtureTask()).status).toBe("admitted");

    const proceed = await registry.markRunningDurable(
      "task-a",
      async () => {
        persisted.push(registry.snapshot().revision);
      },
      {
        onPublish: () => publishes.push(registry.get("task-a")!.lifecycle),
        onPersistFailure: () => failures.push(1),
      },
    );

    expect(proceed).toBe(false);
    expect(persisted).toEqual([]);
    expect(registry.get("task-a")?.lifecycle).toBe("idle");
    // Published as running, then published again once it was rolled back:
    // the surface never keeps a running mark the disk does not carry.
    expect(publishes).toEqual(["running", "idle"]);
    // A lost lease is not a persistence failure; it is a refusal.
    expect(failures).toEqual([]);
  });

  it("S35-TA-1 control: the same running mark persists and lets the turn proceed when nobody steals the lease", async () => {
    const root = await userData();
    const persisted: number[] = [];
    const registry = new LiveTaskRegistry(
      5,
      createPromotionFence(racingLeaseGuard(root, null)),
    );
    expect(registry.admit(fixtureTask()).status).toBe("admitted");

    const proceed = await registry.markRunningDurable(
      "task-a",
      async () => {
        persisted.push(registry.snapshot().revision);
      },
      { onPublish: () => undefined, onPersistFailure: () => undefined },
    );

    expect(proceed).toBe(true);
    expect(persisted).toHaveLength(1);
    expect(registry.get("task-a")?.lifecycle).toBe("running");
  });

  it("S35-TA-1 a later turn's running mark while a live promotion already holds the lease refuses before anything is mutated", async () => {
    const root = await userData();
    const persisted: number[] = [];
    const registry = new LiveTaskRegistry(
      5,
      createPromotionFence(racingLeaseGuard(root, null)),
    );
    expect(registry.admit(fixtureTask()).status).toBe("admitted");
    await holdLeaseInAnotherProcess(root);

    const proceed = await registry.markRunningDurable(
      "task-a",
      async () => {
        persisted.push(1);
      },
      { onPublish: () => undefined, onPersistFailure: () => undefined },
    );

    expect(proceed).toBe(false);
    expect(persisted).toEqual([]);
    expect(registry.get("task-a")?.lifecycle).toBe("idle");
  });

  it("S35-TA-1 a task already running takes no lease at all and proceeds", async () => {
    const root = await userData();
    const guard = racingLeaseGuard(root, null);
    const registry = new LiveTaskRegistry(5, createPromotionFence(guard));
    expect(registry.admit(fixtureTask({ lifecycle: "running" })).status).toBe(
      "admitted",
    );

    const proceed = await registry.markRunningDurable(
      "task-a",
      async () => {
        throw new Error("must not persist");
      },
      { onPublish: () => undefined, onPersistFailure: () => undefined },
    );

    expect(proceed).toBe(true);
    expect(guard.verifies()).toBe(0);
  });

  it("S35-TA-1 a running mark whose durable write fails for an ordinary reason surfaces the failure and still lets the turn proceed", async () => {
    const root = await userData();
    const failures: number[] = [];
    const registry = new LiveTaskRegistry(
      5,
      createPromotionFence(racingLeaseGuard(root, null)),
    );
    expect(registry.admit(fixtureTask()).status).toBe("admitted");

    const proceed = await registry.markRunningDurable(
      "task-a",
      async () => {
        throw new Error("ENOSPC");
      },
      {
        onPublish: () => undefined,
        onPersistFailure: () => failures.push(1),
      },
    );

    // An ordinary persistence failure is surfaced, not turned into a
    // promotion refusal: the turn proceeds exactly as it did before.
    expect(proceed).toBe(true);
    expect(failures).toEqual([1]);
    expect(registry.get("task-a")?.lifecycle).toBe("running");
  });

  it("S35-H1-1 a registry built without a lease guard hands work an unfenced no-op, exactly as before", async () => {
    const registry = new LiveTaskRegistry(5);
    const persisted: string[] = [];
    await expect(
      registry.admitDurable(fixtureTask(), async () => {
        persisted.push("task-a");
      }),
    ).resolves.toMatchObject({ status: "admitted" });
    expect(persisted).toEqual(["task-a"]);
  });
});
