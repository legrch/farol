import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep, lends } from "../support/composition";

// The live tasks are owned by the Go registry, behind the task owner of
// apps/desktop/task/remote.ts, which is tested there with injected ports.
// Nothing else checks which main-process state each port reads or writes, so a
// swapped getter or setter would pass every other test. This asserts the wiring
// as text; it executes nothing from the composition.

const assemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/assembly.ts",
);

// `source` is main, `owner` the assembly, `body` the builder there and `lent`
// what main hands the assembly.
async function factoryBody() {
  const source = composition("tasks");
  const owner = await readFile(assemblySource, "utf8");
  const begin = owner.indexOf("const taskOwner = createRemoteTaskOwner({");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = owner
    .slice(begin, owner.indexOf("\n  });\n", begin) + 6)
    .replace(/\s+/g, " ");
  const from = source.indexOf("const tasks = assembleTasks({");
  expect(from).toBeGreaterThanOrEqual(0);
  const lent = source
    .slice(from, source.indexOf("\n});\n", from) + 4)
    .replace(/\s+/g, " ");
  return { source, owner, body, lent };
}

describe("task owner wiring in main", () => {
  it("lends the Go core's registry and the cells by late getter and setter", async () => {
    const { owner, body, lent } = await factoryBody();
    expect(body).toContain(
      "registry: () => ports.desktopGoCore()?.liveTasks ?? null,",
    );
    expect(body).toContain("selectedTaskId: ports.selectedTaskId,");
    expect(body).toContain("setSelectedTaskId: ports.setSelectedTaskId,");
    expect(body).toContain(
      "selectionMoved: () => { ports.applyLayout(); ports.publishLayout(); },",
    );
    for (const name of [
      "liveTaskRoutes",
      "chatGptHomeUrl",
      "createLiveChatGptRoute",
    ])
      expect(body).toContain(` ${name},`);
    expect(body).toContain(
      "publishTasksState: () => { ports.agentChanged(); publishTasksState(); },",
    );
    expect(lent).toContain(lends("chatGptHomeUrl"));
    expect(lent).toContain(
      "setSelectedTaskId: cells.surface.selectedTaskId.set,",
    );
    expect(lent).toContain("desktopGoCore: cells.desk.goCore.get,");
    // The core owns the live tasks only when the desktop selects it.
    expect(composition("owners")).toContain("startGoCore(");
    // Installed updates wait on the same owner's changes.
    expect(composition("services").replace(/\s+/g, " ")).toContain(
      "saved: async () => (await done.taskOwner.saved()) && (await retainedConversation.saved()) && (await operationLedger.saved()),",
    );
    expect(owner.match(/createRemoteTaskOwner\(/g)).toHaveLength(1);
  });

  it("keeps only thin wrappers, reaching the one lazily built instance", async () => {
    const { owner } = await factoryBody();
    const source = everyStep();
    const wrapper = (header: string, call: string) => {
      const text = `${header}\n  ${call};\n}\n`.replace(/^(?=.)/gm, "  ");
      expect(owner, header).toContain(text);
    };
    wrapper(
      "async function initializeLiveTaskState(): Promise<void> {",
      "await taskOwner.open()",
    );
    expect(owner).not.toMatch(/function storedLiveTaskState\(/);
    // None of the moved bodies is left behind.
    for (const fragment of [
      "LIVE_TASK_STATE_UNAVAILABLE",
      "LIVE_TASK_E2E_SAVE_FAULT",
      "registry.markRunningDurable(",
      "registry.restore(",
      "PrivateLiveTaskStore",
    ]) {
      expect(source).not.toContain(fragment);
      expect(owner).not.toContain(fragment);
    }
  });
});
