import { afterEach, beforeEach, describe, expect, it } from "vitest";
import type {
  RegistryAnswer,
  TaskOwner,
  TaskRef,
} from "../../apps/desktop/task/owner";
import type { ProductTaskAgent } from "../../src/modules/chat/contract/product-task";

// What every task owner answers, whoever holds the tasks: the local owner runs
// it now, and the Go registry's client is to run it over a scripted peer. It
// speaks only through `TaskOwner`; a harness scripts what the owner depends on.

export type TaskOwnerHarness = Readonly<{
  // Opened and holding no task.
  owner: TaskOwner;
  // The next save does not answer: it may or may not have been kept.
  loseNextSave: () => void;
  // Whether a promotion holds the lease from here on.
  holdLease: (held: boolean) => void;
  dispose: () => Promise<void>;
}>;

const agent: ProductTaskAgent = {
  phase: "running",
  workspaceId: "workspace",
  parentDelivery: "not_applicable",
  workspaceEnforcement: "not_applicable",
  resultAvailable: false,
};

function value<T>(answer: RegistryAnswer<T>): T {
  if (answer.status !== "done")
    throw new Error(`${answer.status}: ${answer.code}`);
  return answer.value;
}

const refused = (code: string) => ({ status: "refused", code });

export function describeTaskOwner(
  name: string,
  make: () => Promise<TaskOwnerHarness>,
): void {
  describe(`task owner contract: ${name}`, () => {
    let h: TaskOwnerHarness;
    let owner: TaskOwner;
    beforeEach(async () => {
      h = await make();
      owner = h.owner;
    });
    afterEach(async () => {
      await h.dispose();
    });

    const tasks = () => owner.state?.tasks ?? [];
    const held = (taskId: string) =>
      tasks().find((task) => task.taskId === taskId);
    async function mine(): Promise<TaskRef> {
      const task = value(await owner.admit());
      return owner.ref(task.taskId)!;
    }
    // A task whose page works.
    async function atWork(): Promise<TaskRef> {
      const task = await mine();
      value(await owner.observe(task, { activity: "running" }));
      return task;
    }

    it("admits an owner task as idle and names it by its admission", async () => {
      expect(value(await owner.read()).tasks).toEqual([]);
      const task = value(await owner.admit());
      expect(task).toMatchObject({
        label: "ChatGPT task 1",
        lifecycle: "idle",
      });
      expect(owner.ref(task.taskId)).toEqual({
        taskId: task.taskId,
        turnId: task.turnId,
      });
      expect(owner.conversationUrl(task.taskId)).toBeNull();
      expect(value(await owner.read()).tasks).toEqual(tasks());
      expect(tasks()).toHaveLength(1);
    });

    it("refuses a sixth task", async () => {
      for (let index = 0; index < 5; index += 1) await mine();
      expect(await owner.admit()).toEqual(refused("TASK_CAPACITY_REACHED"));
      expect(tasks()).toHaveLength(5);
    });

    it("refuses an admission while the lease is held", async () => {
      h.holdLease(true);
      expect(await owner.admit()).toEqual(refused("TASK_ROUTE_UNAVAILABLE"));
      expect(tasks()).toEqual([]);
      h.holdLease(false);
      await mine();
      expect(tasks()).toHaveLength(1);
    });

    it("refuses a command about a task it does not hold, or a replaced one", async () => {
      const task = await mine();
      const absent = { taskId: "nobody", turnId: "nothing" };
      const replaced = { taskId: task.taskId, turnId: "replaced" };
      for (const [ref, code] of [
        [absent, "TASK_NOT_FOUND"],
        [replaced, "TASK_TURN_STALE"],
      ] as const) {
        expect(await owner.cancel(ref)).toEqual(refused(code));
        expect(await owner.edit(ref, { pinned: true })).toEqual(refused(code));
        expect(await owner.observe(ref, { activity: "running" })).toEqual(
          refused(code),
        );
        expect(await owner.close(ref)).toEqual(refused(code));
      }
      expect(held(task.taskId)).toMatchObject({
        lifecycle: "idle",
        pinned: false,
      });
    });

    it("renames and pins", async () => {
      const task = await mine();
      value(await owner.edit(task, { label: "Renamed" }));
      value(await owner.edit(task, { pinned: true }));
      expect(held(task.taskId)).toMatchObject({
        label: "Renamed",
        pinned: true,
      });
    });

    it("closes a task once", async () => {
      const task = await mine();
      expect(await owner.close(task)).toEqual({ status: "done", value: null });
      expect(owner.ref(task.taskId)).toBeNull();
      expect(await owner.close(task)).toEqual(refused("TASK_NOT_FOUND"));
    });

    it("answers unknown, never refused, for a change whose save was lost", async () => {
      const task = await mine();
      for (const command of [
        () => owner.edit(task, { label: "Lost" }),
        () => owner.observe(task, { conversation: "https://chatgpt.com/c/l" }),
        () => owner.close(task),
      ]) {
        h.loseNextSave();
        expect(await command()).toMatchObject({ status: "unknown" });
      }
    });

    it("keeps a confirmed Cancel over an idle page, and uses its ticket once", async () => {
      const task = await atWork();
      const { ticket } = value(await owner.cancel(task));
      expect(value(await owner.cancelled(ticket, "cancelled")).lifecycle).toBe(
        "cancelled",
      );
      value(await owner.observe(task, { activity: "idle" }));
      expect(held(task.taskId)?.lifecycle).toBe("cancelled");
      expect(await owner.cancelled(ticket, "cancelled")).toEqual(
        refused("TASK_TURN_STALE"),
      );
    });

    it("never calls a task idle after a Cancel of it ended unknown", async () => {
      const task = await atWork();
      const { ticket } = value(await owner.cancel(task));
      value(await owner.cancelled(ticket, "outcome_unknown"));
      value(await owner.observe(task, { activity: "idle" }));
      expect(held(task.taskId)?.lifecycle).toBe("outcome_unknown");
    });

    it("refuses to cancel an idle task, or one an Agent owes", async () => {
      const task = await mine();
      expect(await owner.cancel(task)).toEqual(refused("TASK_NOT_RUNNING"));
      value(await owner.observe(task, { agent }));
      expect(await owner.cancel(task)).toEqual(
        refused("AGENT_ALREADY_RUNNING"),
      );
    });

    it("follows the activity of a task's page", async () => {
      const task = await mine();
      for (const [activity, lifecycle] of [
        ["idle", "idle"],
        ["running", "running"],
        ["idle", "completed"],
        ["outcome_unknown", "outcome_unknown"],
        ["idle", "outcome_unknown"],
      ] as const) {
        value(await owner.observe(task, { activity }));
        expect(held(task.taskId)?.lifecycle, activity).toBe(lifecycle);
      }
    });

    it("fails an idle task whose window does not load, until it does", async () => {
      const task = await mine();
      value(await owner.observe(task, { window: "failed" }));
      expect(held(task.taskId)?.lifecycle).toBe("failed");
      value(await owner.observe(task, { window: "opened" }));
      expect(held(task.taskId)?.lifecycle).toBe("idle");
      value(await owner.observe(task, { activity: "running" }));
      value(await owner.observe(task, { window: "failed" }));
      expect(held(task.taskId)?.lifecycle).toBe("running");
    });

    it("holds what is observed of a task", async () => {
      const task = await mine();
      const conversation = "https://chatgpt.com/c/one";
      const context = {
        epoch: 2,
        phase: "active",
        source: null,
        code: null,
      } as const;
      value(await owner.observe(task, { conversation }));
      value(await owner.observe(task, { context }));
      value(await owner.observe(task, { agent }));
      expect(owner.conversationUrl(task.taskId)).toBe(conversation);
      expect(held(task.taskId)).toMatchObject({ context, agent });
      value(await owner.observe(task, { agent: null }));
      expect(held(task.taskId)?.agent ?? null).toBeNull();
    });

    it("drains at the revision it holds, and takes no new command", async () => {
      await atWork();
      expect(value(await owner.drain())).toBe(owner.state!.revision);
      expect(await owner.admit()).toEqual(
        refused("TASK_OPERATION_IN_PROGRESS"),
      );
    });
  });
}
