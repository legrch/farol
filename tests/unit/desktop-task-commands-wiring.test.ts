import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep, lends } from "../support/composition";

// The `task.*` command switch lives in apps/desktop/task/command.ts and is
// tested there with injected ports. Nothing else checks which main-process
// state each port reads or writes, so a swapped getter or setter would pass
// every other test. This asserts the wiring as text; it executes nothing from
// main.ts.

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
  const source = composition("tasks");
  const owner = await readFile(dispatchSource, "utf8");
  const begin = owner.indexOf("function taskCommands() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = owner
    .slice(begin, owner.indexOf("\n  }\n", begin) + 4)
    .replace(/\s+/g, " ");
  const from = source.indexOf("const tasks = assembleTasks({");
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

const stateSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/host/state.ts",
);

describe("task commands wiring in main", () => {
  it("lends each cell as a late getter", async () => {
    const { owner, body, lent, passed } = await factoryBody();
    for (const [port, member] of Object.entries({
      activeProductAgentSession: "agent.session.get",
      persistedProductAgentExpiry: "agent.expiry.get",
      productAgentStore: "agent.store.get",
      selectedTaskId: "ports.selectedTaskId",
      configuration: "ports.configuration",
      chatGptRoute: "ports.chatGptRoute",
    }))
      expect(body).toContain(` ${port}: ${member},`);
    for (const name of [
      "selectedTaskId",
      "configuration",
      "chatGptRoute",
    ] as const) {
      expect(passed).toContain(` ${name}: ports.${name},`);
      expect(lent).toContain(lends(name));
    }
    const state = await readFile(stateSource, "utf8");
    for (const declaration of [
      "selectedTaskId: createCell<string>(selectedTaskId),",
      'section: createCell<SurfaceSection>("browser"),',
      "setupOpen: createCell(true),",
      'overlay: createCell<ShellOverlay>("none"),',
      "configuration: createCell<ProductConfigurationService | null>(null),",
      "route: createCell<ChatGptRoute | null>(null),",
      "agent: agentCells(),",
    ])
      expect(state).toContain(declaration);
    expect(owner).toContain("let taskCommandsCache");
  });

  it("gives every setter the cell it names", async () => {
    const { body, lent, passed } = await factoryBody();
    for (const [setter, cellName] of Object.entries({
      setSelectedTaskId: "selectedTaskId",
      setSection: "section",
      setShellOverlay: "overlay",
      setSetupOpen: "setupOpen",
    })) {
      expect(body).toContain(` ${setter}: ports.${setter},`);
      expect(passed).toContain(` ${setter}: ports.${setter},`);
      expect(lent).toContain(` ${setter}: cells.surface.${cellName}.set,`);
    }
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
      "owner",
      "writable",
      "liveTaskRoutes",
      "publishTasksState",
      "openLiveTaskSurface",
      "createLiveChatGptRoute",
    ]) {
      expect(body).toContain(` ${name}: ports.${name},`);
      if (name !== "owner" && name !== "writable")
        expect(passed).toContain(` ${name},`);
    }
    // The one task owner and its answer about the open file.
    expect(passed).toContain(
      " owner: taskOwner, writable: taskOwner.writable,",
    );
    // A Cancel names the epoch of the task's route at the call.
    expect(body).toContain(
      "turnEpoch: (taskId) => ports.liveTaskRoutes.get(taskId)?.pageTurnEpoch() ?? null,",
    );
    for (const name of [
      "applyLayout",
      "publishLayout",
      "chatGptTaskAdmissionReady",
    ]) {
      expect(body).toContain(` ${name}: ports.${name},`);
      expect(passed).toContain(` ${name}: ports.${name},`);
    }
    const host = composition("host").replace(/\s+/g, " ");
    for (const name of ["applyLayout", "publishLayout"]) {
      expect(lent).toContain(` ${name}: later.${name},`);
      expect(host).toContain(` ${name}: () => navigation.${name}(),`);
    }
    expect(lent).toContain(
      " chatGptTaskAdmissionReady: base.chatGptTaskAdmissionReady,",
    );
    expect(body).toContain(
      "desktopAdmission: ports.desktopAdmission(), demoMode:",
    );
    expect(lent).toContain(" desktopAdmission: later.desktopAdmission,");
    expect(host).toContain(
      " desktopAdmission: () => services.desktopAdmission,",
    );
    expect(body).toContain("routeBTaskLifecycle: ports.routeBTaskLifecycle,");
    expect(passed).toContain(
      "routeBTaskLifecycle: thread.routeBTaskLifecycle,",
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
    const { owner } = await factoryBody();
    const source = everyStep();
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
