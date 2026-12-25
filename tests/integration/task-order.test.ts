import { readFileSync } from "node:fs";
import { randomUUID } from "node:crypto";
import { describe, expect, it } from "vitest";

import {
  ProductTaskCommandSchema,
  type ProductTask,
} from "../../src/modules/chat/contract/product-task";
import { createTaskLifecycle } from "../../apps/desktop/runtime/lifecycle";
import { orderAnswer, orderRows, orderTable, TABLE } from "../support/order";
import { orderSteps } from "../support/tasks";
import {
  createTaskCommands,
  type TaskCommandsPorts,
} from "../../apps/desktop/task/command";
import { TaskMutationGate } from "../../apps/desktop/task/gate";
import type { TaskOwner } from "../../apps/desktop/task/owner";

// The order in which a task command is refused, over every combination of what
// the desktop knows. The table was written by the TypeScript that decided it; Go
// now answers the same rows, and this shows that the desktop tells Go what each
// row says and answers what Go judged.

type Facts = Readonly<Record<string, string>>;

const WORKSPACE = "00000000-0000-4000-8000-000000000001";

function agentOf(task: string): ProductTask["agent"] | undefined {
  const phase = {
    running: "running",
    undelivered: "completed",
    delivered: "completed",
    unresolved: "outcome_unknown",
  }[task] as "running" | "completed" | "outcome_unknown" | undefined;
  if (!phase) return undefined;
  return {
    assignmentBindingSha256: "a".repeat(64),
    phase,
    workspaceId: WORKSPACE,
    parentDelivery: task === "delivered" ? "acknowledged" : "not_applicable",
    workspaceEnforcement: "verified",
    resultAvailable: false,
  };
}

async function outcome(command: string, facts: Facts): Promise<string> {
  const taskId = randomUUID();
  const agent = agentOf(facts.task!);
  const task: ProductTask = {
    taskId,
    sessionId: randomUUID(),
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
    ...(agent ? { agent } : {}),
  };
  const held = facts.task === "none" ? null : task;
  const reached: string[] = [];
  const table = orderTable();
  // Go, answering from the table over what it was told and what it holds.
  const steps: TaskOwner["steps"] = async (query) => {
    const answer = orderAnswer(table, query.command, {
      ...Object.fromEntries(
        Object.entries(query).map(([name, value]) => [
          name,
          value === true ? "1" : value === false ? "0" : String(value),
        ]),
      ),
      task: facts.task!,
    });
    return /^[A-Z_]+$/.test(answer)
      ? { status: "refused", code: answer }
      : { status: "done", value: orderSteps(answer) };
  };
  const gate = new TaskMutationGate();
  if (facts.pending === "1") gate.tryEnter();
  // Another close of the same task, which never ends.
  let closing = facts.busy === "1";
  const lifecycle = createTaskLifecycle({
    steps: (query) => (closing ? new Promise(() => undefined) : steps(query)),
    removeTask: async () => {
      reached.push("close");
      return held
        ? { status: "done", value: null }
        : { status: "refused", code: "TASK_NOT_FOUND" };
    },
    deleteContext: async () => {
      reached.push("context");
      return "deleted";
    },
    disposeRoute: () => undefined,
  });

  if (closing) {
    void lifecycle.close(taskId, {
      closed: false,
      demo: false,
      pending: false,
      writable: true,
    });
    closing = false;
  }

  const kind = command === "create" ? "create-chatgpt" : command;
  const request = {
    create: { kind: "task.create-chatgpt" },
    activate: { kind: "task.activate", taskId },
    rename: { kind: "task.rename", taskId, label: "Renamed" },
    pin: { kind: "task.pin", taskId, pinned: true },
    close: { kind: "task.close", taskId },
    cancel: { kind: "task.cancel", taskId },
  }[command] ?? { kind };
  const route = {
    setTitle: () => undefined,
    holdSend: () => () => undefined,
    cancelActiveTask: async () => "cancelled" as const,
  };
  const done = { status: "done", value: task } as const;
  const ports = {
    parseCommand: (value: unknown) => ProductTaskCommandSchema.safeParse(value),
    taskFailure: (error: string) => error,
    taskSuccess: () => "done",
    desktopAdmission: {
      closed: () => facts.closed === "1",
      engineDown: () => false,
      hurry: () => () => undefined,
    },
    demoMode: facts.demo === "1",
    taskMutations: gate,
    owner: {
      steps,
      state: { revision: 1, tasks: held ? [held] : [] },
      ref: () => (held ? { taskId, turnId: held.turnId } : null),
      read: async () => done,
      admit: async () => {
        reached.push("create");
        return done;
      },
      cancel: async () => {
        reached.push("page");
        return { status: "done", value: { revision: 1, ticket: "t" } };
      },
      cancelled: async () => done,
      observe: async () => done,
      edit: async () => {
        reached.push(command);
        return done;
      },
    },
    writable: () => facts.writable === "1",
    turnEpoch: () => 1,
    liveTaskRoutes: new Map(facts.route === "1" ? [[taskId, route]] : []),
    selectedTaskId: () => taskId,
    setSelectedTaskId: () => undefined,
    setSection: () => undefined,
    setShellOverlay: () => undefined,
    setSetupOpen: () => undefined,
    chatGptRoute: () => (facts.page === "1" ? {} : null),
    taskLifecycle: lifecycle,
    applyLayout: () => undefined,
    publishLayout: () => undefined,
    publishTasksState: () => undefined,
    openLiveTaskSurface: async () => {
      if (command === "activate") reached.push("activate");
      return true;
    },
    chatGptTaskAdmissionReady: () => facts.ready === "1",
    createLiveChatGptRoute: () => route,
    recordAgentUnknown: async () => {
      reached.push("agent");
      return done;
    },
  } as unknown as TaskCommandsPorts<string>;
  const result = await createTaskCommands<string>(ports).run(request);
  // Cancel of an earlier version's Agent: recorded, and answered as unknown.
  if (result === "AGENT_ASSIGNMENT_OUTCOME_UNKNOWN") return reached[0]!;
  return result === "done" ? reached[0]! : result;
}

describe("the order of refusals of a task command", () => {
  it("answers every row of the table", async () => {
    const rows = orderRows();
    const table = readFileSync(TABLE, "utf8").trimEnd().split("\n");
    expect(table).toHaveLength(rows.length);
    for (const [index, row] of rows.entries()) {
      expect(`${row.line} => ${await outcome(row.command, row.facts)}`).toBe(
        table[index],
      );
    }
  });
});
