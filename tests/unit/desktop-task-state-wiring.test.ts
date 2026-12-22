import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition } from "../support/composition";

// The task state predicates, the observed `task.*` entry and the take-once ports
// Quit claims. main.ts exports nothing and no test loads it, so what it lends
// is asserted as text.

async function flatSource(file: string): Promise<string> {
  return (await readFile(file, "utf8")).replace(/\s+/g, " ");
}

const owned = (name: string) =>
  path.resolve(import.meta.dirname, "../../apps/desktop", name);

describe("task state in the composition", () => {
  it("counts a running or unacknowledged agent as an operation", async () => {
    const source = await flatSource(owned("task/native.ts"));
    expect(source).toContain(
      'liveTaskRegistry .snapshot() .tasks.find( (task) => task.agent?.phase === "running" || (task.agent?.phase === "completed" && task.agent.parentDelivery !== "acknowledged"), )?.taskId ?? null',
    );
    expect(source).toContain(
      "agent.check.get() !== null || agent.session.get() !== null || pendingProductAgentTaskId() !== null",
    );
  });

  it("observes only a command that parses", async () => {
    expect(await flatSource(owned("task/dispatch.ts"))).toContain(
      'const parsed = ProductTaskCommandSchema.safeParse(value); if (!parsed.success) return runProductTaskCommandObserved(value); return observeOperation( ports.operationsStore(), { source: "Codex", kind: `task.${parsed.data.kind}`, target: {} }, () => runProductTaskCommandObserved(value), );',
    );
  });

  it("marks attachment staging unready when its startup cleanup fails", async () => {
    expect(composition("startup").replace(/\s+/g, " ")).toContain(
      "await settleAttachmentStaging( () => cells.chatTask.stagingCleanups.track(() => cleanupChatGptAttachmentStaging(statePaths().attachmentStaging), ), () => cells.chatTask.stagingReady.set(false), );",
    );
    expect(await flatSource(owned("chat/staging.ts"))).toContain(
      "if (!(await cleanupAttachmentStaging(cleanup))) markUnready();",
    );
  });

  it("lets Quit read and clear each claimed owner in one step", () => {
    const source = composition("quit").replace(/\s+/g, " ");
    for (const [port, slot] of [
      ["takeAttachmentTask", "chatTask.attachmentTask"],
      ["takeAgentCheck", "agent.check"],
      ["takeProductAgent", "agent.session"],
      ["takePersistedProductAgentExpiry", "agent.expiry"],
    ])
      expect(source).toContain(` ${port}: cells.${slot}.take,`);
  });
});
