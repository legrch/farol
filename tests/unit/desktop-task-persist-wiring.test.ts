import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep, lends } from "../support/composition";

// The live-task persistence lives in apps/desktop/task/persist.ts and is tested
// there with injected ports. Nothing else checks which main-process state each
// port reads or writes, so a swapped getter or setter would pass every other
// test. This asserts the wiring as text; it executes nothing from the composition.

const assemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/assembly.ts",
);

// `source` is main, `owner` the assembly, `body` the builder there and `lent`
// what main hands the assembly.
async function factoryBody() {
  const source = composition("tasks");
  const owner = await readFile(assemblySource, "utf8");
  const begin = owner.indexOf("function taskPersist() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = owner
    .slice(begin, owner.indexOf("\n  }\n", begin) + 4)
    .replace(/\s+/g, " ");
  const from = source.indexOf("const tasks = assembleTasks({");
  expect(from).toBeGreaterThanOrEqual(0);
  const lent = source
    .slice(from, source.indexOf("\n});\n", from) + 4)
    .replace(/\s+/g, " ");
  return { source, owner, body, lent };
}

const stateSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/host/state.ts",
);

describe("task persist wiring in main", () => {
  it("lends each task cell as a late getter and a setter", async () => {
    const { owner, body, lent } = await factoryBody();
    for (const [port, member] of Object.entries({
      liveTaskStore: "taskState.store.get",
      setLiveTaskStore: "taskState.store.set",
      liveTaskPersistence: "taskState.persistence.get",
      setLiveTaskPersistence: "taskState.persistence.set",
      setLiveTaskRegistryRestored: "taskState.registryRestored.set",
      setSelectedTaskId: "ports.setSelectedTaskId",
    }))
      expect(body).toContain(`${port}: ${member},`);
    expect(body).toContain(" chatGptHomeUrl,");
    expect(lent).toContain(lends("chatGptHomeUrl"));
    expect(lent).toContain(
      "setSelectedTaskId: cells.surface.selectedTaskId.set,",
    );
    expect(lent).toContain(" taskState: cells.taskState,");
    const state = await readFile(stateSource, "utf8");
    for (const declaration of [
      "taskState: taskCells(),",
      "selectedTaskId: createCell<string>(selectedTaskId),",
      "homeUrl: createCell<string>(CHATGPT_HOME),",
    ])
      expect(state).toContain(declaration);
    // Installed updates wait on the same write chain.
    expect(composition("services")).toContain(
      "persistence: () => cells.taskState.persistence.get()",
    );
    expect(owner).toContain("let taskPersistCache");
  });

  it("shares each const owner and function by reference and builds the real store", async () => {
    const { body, lent } = await factoryBody();
    for (const name of [
      "liveTaskRegistry",
      "liveTaskRoutes",
      "liveTaskConversationUrls",
      "statePaths",
      "createLiveChatGptRoute",
      "publishTasksState",
      "surfaceLiveTaskPersistenceFailure",
      "env",
    ])
      expect(body).toContain(` ${name},`);
    expect(body).toContain(
      "openStore: (root, hooks) => new PrivateLiveTaskStore({ root }, hooks),",
    );
    expect(lent).toContain(" env: process.env, statePaths,");
  });

  it("keeps only thin wrappers, reaching the one lazily built instance", async () => {
    const { owner } = await factoryBody();
    const source = everyStep();
    const wrapper = (header: string, call: string) => {
      const text = `${header}\n  ${call};\n}\n`.replace(/^(?=.)/gm, "  ");
      expect(owner, header).toContain(text);
    };
    wrapper(
      "function persistLiveTaskState(): Promise<void> {",
      "return taskPersist().persist()",
    );
    wrapper(
      "async function markLiveTaskRunningDurable(taskId: string): Promise<boolean> {",
      "return taskPersist().markRunningDurable(taskId)",
    );
    wrapper(
      "async function initializeLiveTaskState(): Promise<void> {",
      "return taskPersist().initialize()",
    );
    expect(owner).not.toMatch(/function storedLiveTaskState\(/);
    // None of the moved bodies is left behind.
    for (const fragment of [
      "LIVE_TASK_STATE_UNAVAILABLE",
      "LIVE_TASK_E2E_SAVE_FAULT",
      "liveTaskRegistry.markRunningDurable(",
      "liveTaskRegistry.restore(",
    ]) {
      expect(source).not.toContain(fragment);
      expect(owner).not.toContain(fragment);
    }
  });
});
