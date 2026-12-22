import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";

// The `task.*` command switch lives in apps/desktop/task/command.ts and is
// tested there with injected ports. Nothing else checks which main-process
// state each port reads or writes, so a swapped getter or setter would pass
// every other test. This asserts the wiring as text; it executes nothing from
// main.ts.

const mainSource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/main.ts",
);
const dispatchSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/dispatch.ts",
);
const assemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/assembly.ts",
);

// `source` is main, `owner` the assembly, `body` the builder there and `lent`
// what main hands the assembly.
async function factoryBody() {
  const source = await readFile(mainSource, "utf8");
  const owner = await readFile(dispatchSource, "utf8");
  const begin = owner.indexOf("function taskCommands() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = owner
    .slice(begin, owner.indexOf("\n  }\n", begin) + 4)
    .replace(/\s+/g, " ");
  const from = source.indexOf("} = assembleTasks({");
  expect(from).toBeGreaterThanOrEqual(0);
  const lent = source
    .slice(from, source.indexOf("\n});\n", from) + 4)
    .replace(/\s+/g, " ");
  const assembly = await readFile(assemblySource, "utf8");
  const at = assembly.indexOf("assembleTaskDispatch({");
  expect(at).toBeGreaterThanOrEqual(0);
  const passed = assembly
    .slice(at, assembly.indexOf("\n  });\n", at) + 6)
    .replace(/\s+/g, " ");
  return { source, owner, body, lent, passed };
}

describe("task commands wiring in main", () => {
  it("lends each cell and main let as a late getter", async () => {
    const { source, owner, body, lent, passed } = await factoryBody();
    for (const [port, member] of Object.entries({
      liveTaskStore: "taskState.store.get",
      activeProductAgentSession: "agent.session.get",
      persistedProductAgentExpiry: "agent.expiry.get",
      productAgentStore: "agent.store.get",
      selectedTaskId: "ports.selectedTaskId",
      configuration: "ports.configuration",
      chatGptRoute: "ports.chatGptRoute",
    }))
      expect(body).toContain(` ${port}: ${member},`);
    for (const name of ["selectedTaskId", "configuration", "chatGptRoute"]) {
      expect(passed).toContain(` ${name}: ports.${name},`);
      expect(lent).toContain(` ${name}: () => ${name},`);
    }
    // The lets stay declared in main: their other readers are untouched.
    for (const declaration of [
      "let selectedTaskId: string",
      "let section: SurfaceSection",
      "let setupOpen = true;",
      "let shellOverlay: ShellOverlay",
      "let configuration: ProductConfigurationService | null = null;",
      "let chatGptRoute: ChatGptRoute | null = null;",
      "const agent = agentCells();",
    ])
      expect(source).toContain(declaration);
    expect(owner).toContain("let taskCommandsCache");
  });

  it("gives every setter the cell or the let it names", async () => {
    const { body, lent, passed } = await factoryBody();
    for (const [setter, name] of Object.entries({
      setSelectedTaskId: "selectedTaskId",
      setSection: "section",
      setShellOverlay: "shellOverlay",
      setSetupOpen: "setupOpen",
    })) {
      expect(body).toContain(` ${setter}: ports.${setter},`);
      expect(passed).toContain(` ${setter}: ports.${setter},`);
      expect(lent).toContain(`${setter}: (value) => { ${name} = value; },`);
    }
    expect(body).toContain(" setLiveTaskStore: taskState.store.set,");
    expect(body).toContain(
      " setPersistedProductAgentExpiry: agent.expiry.set,",
    );
  });

  it("shares each const owner and main helper by reference", async () => {
    const { body, lent, passed } = await factoryBody();
    for (const name of [
      "taskFailure",
      "taskSuccess",
      "demoMode",
      "taskMutations",
      "liveTaskRegistry",
      "liveTaskRoutes",
      "liveTaskConversationUrls",
      "publishTasksState",
      "openLiveTaskSurface",
      "persistLiveTaskState",
      "surfaceLiveTaskPersistenceFailure",
      "createLiveChatGptRoute",
    ]) {
      expect(body).toContain(` ${name}: ports.${name},`);
      expect(passed).toContain(` ${name},`);
    }
    for (const name of [
      "applyLayout",
      "publishLayout",
      "chatGptTaskAdmissionReady",
    ]) {
      expect(body).toContain(` ${name}: ports.${name},`);
      expect(passed).toContain(` ${name}: ports.${name},`);
    }
    expect(lent).toContain(" applyLayout: () => applyLayout(),");
    expect(lent).toContain(" publishLayout: () => publishLayout(),");
    expect(lent).toContain(" chatGptTaskAdmissionReady,");
    expect(body).toContain(
      "desktopAdmission: ports.desktopAdmission(), demoMode:",
    );
    expect(lent).toContain(" desktopAdmission: () => desktopAdmission,");
    expect(body).toContain("routeBTaskLifecycle: ports.routeBTaskLifecycle,");
    expect(passed).toContain(
      "routeBTaskLifecycle: thread.routeBTaskLifecycle, turnLifecycle: thread.routeBTurns,",
    );
    for (const name of [
      "pendingProductAgentTaskId",
      "productAgentAssignmentBinding",
      "productAgentAssignmentMatches",
      "productAgentUnknownSummaryFromTask",
      "persistProductAgentSummary",
      "executeProductAgent",
      "cancelProductAgentTask",
    ])
      expect(body).toContain(` ${name}: native.${name},`);
    expect(body).toContain(" randomUUID,");
    expect(body).toContain(
      "parseCommand: (value) => ProductTaskCommandSchema.safeParse(value),",
    );
    expect(body).toContain(
      "productAgentEnabled: FAROL_BACKED_PRODUCT_AGENT_ENABLED,",
    );
    expect(body).toContain("buildId: ports.buildIdentity.buildId,");
    expect(body).toContain("now: () => Date.now(),");
  });

  it("keeps only the thin wrapper, reaching the one lazily built instance", async () => {
    const { source, owner } = await factoryBody();
    expect(owner).toContain(
      "  function runProductTaskCommandObserved(\n    value: unknown,\n  ): Promise<ProductTaskCommandResult> {\n    return taskCommands().run(value);\n  }\n",
    );
    // The observing wrapper still reaches it through that function.
    expect(owner).toContain("() => runProductTaskCommandObserved(value),");
    // None of the moved bodies is left behind.
    for (const fragment of [
      "task.activate",
      "task.start-agent",
      "task.rejoin-agent",
      "task.create-chatgpt",
      "ChatGPT task ${ordinal}",
      "startAgentDurable",
      "admitProductAgentRejoin",
      "resolveProductAgentScope",
      "function productAgentInput(",
    ]) {
      expect(source).not.toContain(fragment);
      expect(owner).not.toContain(fragment);
    }
  });
});
