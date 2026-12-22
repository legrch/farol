import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";

// The task state predicates and the take-once ports Quit claims. main.ts
// exports nothing and no test loads it, so this asserts them as text.

const mainSource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/main.ts",
);

async function flatSource(): Promise<string> {
  return (await readFile(mainSource, "utf8")).replace(/\s+/g, " ");
}

describe("task state in main", () => {
  it("counts a running or unacknowledged agent as an operation", async () => {
    const source = await flatSource();
    expect(source).toContain(
      'liveTaskRegistry .snapshot() .tasks.find( (task) => task.agent?.phase === "running" || (task.agent?.phase === "completed" && task.agent.parentDelivery !== "acknowledged"), )?.taskId ?? null',
    );
    expect(source).toContain(
      "activeCodexAgentCheck !== null || activeProductAgentSession !== null || pendingProductAgentTaskId() !== null",
    );
  });

  it("observes only a command that parses", async () => {
    expect(await flatSource()).toContain(
      'const parsed = ProductTaskCommandSchema.safeParse(value); if (!parsed.success) return runProductTaskCommandObserved(value); return observeOperation( operationsStore(), { source: "Codex", kind: `task.${parsed.data.kind}`, target: {} }, () => runProductTaskCommandObserved(value), );',
    );
  });

  it("lets Quit read and clear each claimed owner in one step", async () => {
    const source = await flatSource();
    for (const [port, local, name] of [
      ["takeAttachmentTask", "task", "pendingChatGptAttachmentTask"],
      ["takeAgentCheck", "check", "activeCodexAgentCheck"],
      ["takeProductAgent", "session", "activeProductAgentSession"],
      [
        "takePersistedProductAgentExpiry",
        "expiry",
        "persistedProductAgentExpiry",
      ],
    ])
      expect(source).toContain(
        `${port}: () => { const ${local} = ${name}; ${name} = null; return ${local}; },`,
      );
  });
});
