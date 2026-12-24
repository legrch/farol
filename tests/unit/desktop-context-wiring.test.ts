import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep } from "../support/composition";

// The Route B and context host lives in apps/desktop/task/context.ts and is
// tested there with injected ports. Nothing else checks which main-process
// state each port reads, or that every reader in main still reads the owner's
// cell at the place it always did, so a swapped getter or a reader left on a
// stale copy would pass every other test. This asserts the wiring as text; it
// executes nothing from the composition.

const collectSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/host/collect.ts",
);
const quitSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/host/quit.ts",
);
const connectorAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/connector/assembly.ts",
);
const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);

const threadSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/thread.ts",
);
const assemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/assembly.ts",
);
const launchSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/launch.ts",
);
const fixtureSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/dev/fixture.ts",
);

// `block` is the context host's construction in the thread assembly, `flat` all
// of main and the two assemblies, `source` main alone.
async function read() {
  const source = everyStep();
  const thread = await readFile(threadSource, "utf8");
  const assembly = await readFile(assemblySource, "utf8");
  const begin = thread.indexOf("\n  const contextHost = createContextHost({");
  expect(begin).toBeGreaterThanOrEqual(0);
  const block = thread
    .slice(begin, thread.indexOf("\n  });\n", begin) + 6)
    .replace(/\s+/g, " ");
  return {
    source,
    thread,
    assembly,
    block,
    flat: source.replace(/\s+/g, " "),
    threadFlat: thread.replace(/\s+/g, " "),
    assemblyFlat: assembly.replace(/\s+/g, " "),
  };
}

describe("Route B and context host wiring in main", () => {
  it("lends each task cell and the relay as a late getter", async () => {
    const { block, flat } = await read();
    // What a restart may sweep by is the task owner's own answer, over the
    // cells it was lent.
    expect(block).toContain(" tasksLoaded,");
    const { assemblyFlat } = await read();
    expect(assemblyFlat).toContain(" tasksLoaded: taskOwner.loaded,");
    expect(assemblyFlat).toContain(
      " registry: () => ports.desktopGoCore()?.liveTasks ?? null,",
    );
    expect(block).toContain(" callerRelay: ports.callerRelay,");
    expect(flat).toContain(" callerRelay: () => services.bridge.relay.get(),");
    expect(composition("tasks")).toContain(
      "desktopGoCore: cells.desk.goCore.get,",
    );
  });

  it("shares each const owner, main helper and constructor by reference, assigning nothing back", async () => {
    const { thread, block } = await read();
    for (const name of [
      "contextOwnerId",
      "contextProviderProfileId",
      "contextModel",
      "owner",
      "liveTaskRoutes",
      "publishTasksState",
      "openLiveTaskSurface",
      "createLiveChatGptRoute",
      "createContextSummaryFallbackRoute",
      "createCodexContextController",
      "startRouteBRuntime",
    ]) {
      expect(block).toContain(` ${name},`);
      expect(thread).not.toMatch(new RegExp(`\\blet ${name}\\b`));
    }
    expect(block).toContain(" routeBTaskSurfaces: routeBTaskLifecycle,");
    expect(block).toContain(" routeTurnOwner: routeTurns.owner,");
    expect(block).not.toMatch(/\(value\) =>/);
    expect(block).not.toMatch(/ set[A-Z]\w*:/);
  });

  it("declares none of the four handles in main and keeps neither initializer nor the moved bodies", async () => {
    const { source, thread, assembly } = await read();
    const all = source + thread + assembly;
    const flat = all.replace(/\s+/g, " ");
    for (const name of [
      "codexContextController",
      "summaryExecutionFence",
      "summaryFenceRecovery",
      "routeBRuntime",
    ]) {
      expect(all).not.toMatch(new RegExp(`\\blet ${name}\\b`));
      expect(all).not.toMatch(new RegExp(`\\b${name}\\s*=[^=>]`));
    }
    // The drain, supervisor and start ports keep their names, each reading
    // the owner's cell.
    expect(all).not.toMatch(/\bcodexContextController\b/);
    for (const name of [
      "initializeRouteBRuntime",
      "initializeCodexContextController",
      "reconcileContextAfterRestart",
      "recordSummaryFenceRecovery",
    ])
      expect(all).not.toContain(`function ${name}`);
    for (const fragment of [
      "TASK_STATE_UNAVAILABLE",
      "TASK_CAPACITY_REACHED",
      "Codex task ${ordinal}",
      "summary-fence-recovery.json",
      "sweepOrphanTaskContexts(",
      "recoverSummaryExecutionFence(",
      "new PrivateExecutionFence({ root: statePaths",
    ])
      expect(flat).not.toContain(fragment);
    expect(all.match(/createContextHost\(/g)).toHaveLength(1);
  });

  it("reaches the one owner for the context, the admission and Go's turns", async () => {
    const { threadFlat, assemblyFlat } = await read();
    // Go's context owner is asked over the core's one bridge too.
    expect(threadFlat).toContain(" connectContextSession,");
    expect(assemblyFlat).toContain(
      " connectContextSession: (callbacks) => ports.desktopGoCore()?.connectContextSession(callbacks) ?? null,",
    );
    expect(threadFlat).toContain(
      " openTask: (threadId, claim) => contextHost.openRouteBTask(threadId, claim),",
    );
    // Go's turns come over the core's one bridge; what they wrote is read by
    // the task owner, and Quit waits for them before it seals the tasks.
    expect(threadFlat).toContain(" connect: ports.connectRouteTurns,");
    expect(assemblyFlat).toContain(
      " connectRouteTurns: (callbacks) => ports.desktopGoCore()?.connectRouteTurns(callbacks) ?? null,",
    );
    expect(assemblyFlat).toContain(" tasksChanged: taskOwner.refresh,");
    expect(assemblyFlat).toContain(
      "return taskOwner.seal( deadlineAt, Promise.all([thread.routeTurns.close(), context]).then( ([written]) => written, ), );",
    );
    expect(assemblyFlat).toContain(
      "function stopTaskAdmission(): void { void thread.routeTurns.close(); void drainContext(); }",
    );
  });

  it("builds the owner after the Route B surfaces, at module level and before main", async () => {
    const { thread, assembly } = await read();
    const created = thread.indexOf(
      "\n  const contextHost = createContextHost({",
    );
    const surfaces = thread.indexOf(
      "\n  const routeBTaskLifecycle = createRouteBTaskLifecycle({",
    );
    expect(surfaces).toBeGreaterThanOrEqual(0);
    expect(created).toBeGreaterThan(surfaces);
    for (const earlier of [
      "\n  const taskMutations = ",
      "\n  const liveTaskRoutes = ",
      "\n  const taskOwner = ",
    ]) {
      const at = assembly.indexOf(earlier);
      expect(at, earlier).toBeGreaterThanOrEqual(0);
      expect(assembly.indexOf("assembleTaskThread({"), earlier).toBeGreaterThan(
        at,
      );
    }
    // The task step is composed before any startup step can run.
    expect(composition("tasks")).toContain("const tasks = assembleTasks({");
    const host = composition("host");
    expect(
      host.indexOf("composeTasks(base, authority, {"),
    ).toBeGreaterThanOrEqual(0);
    expect(host.indexOf("composeTasks(base, authority, {")).toBeLessThan(
      host.indexOf("startDesktop("),
    );
  });

  it("starts the context controller, its recovery and Route B in that order at startup", async () => {
    const { source } = await read();
    const code = source.replace(/^\s*\/\/.*$/gm, "").replace(/\s+/g, " ");
    expect(code).toContain(
      "proceed: () => void, ): Promise<void> { await startEngineContext(done, process.env, proceed); }",
    );
    expect(code).toContain(
      'await runDesktopStartupBoundary("context", async () => { await recoverEngineContext(done, proceed); await startModelRoute(done, process.env, proceed); });',
    );
    const flat = (await readFile(launchSource, "utf8")).replace(/\s+/g, " ");
    expect(flat).toContain(
      "await done.contextHost.initializeCodexContextController(); proceed(); await done.contextHost.reconcileContextAfterRestart(); proceed(); }",
    );
    expect(flat).toContain(
      "await done.bridge.initializeCallerRelay(); proceed(); if (FAROL_MODEL_ENABLED) await done.contextHost.initializeRouteBRuntime(); }",
    );
    for (const call of [
      "initializeCodexContextController",
      "reconcileContextAfterRestart",
      "initializeRouteBRuntime",
    ])
      expect(
        flat.match(new RegExp(`await done\\.contextHost\\.${call}\\(`, "g")),
      ).toHaveLength(1);
  });

  it("reads the fence, the controller and the runtime through the cells where the Route B lifecycle does", async () => {
    const { threadFlat } = await read();
    expect(threadFlat).toContain(
      "owns: (taskId) => contextHost.routeB.get()?.owns(taskId) ?? false,",
    );
    expect(threadFlat).toContain(
      'deleteContext: (taskId) => { // A store this launch left alone keeps what it holds. if (contextHost.recovery.get()?.status === "untouched") { return Promise.resolve("none"); } // Without Go\'s context owner nothing shows the context is gone. const controller = contextHost.controller.get(); return controller ? controller.delete(taskId, contextModel) : Promise.resolve("failed"); },',
    );
  });

  it("lends the fence recovery and the runtime to the other owners as getters on the cells", async () => {
    const { source } = await read();
    expect(
      source.match(
        /summaryFenceRecovery: \(\) => done\.contextHost\.recovery\.get\(\),/g,
      ),
    ).toHaveLength(1);
    expect(
      source.match(
        /routeBRuntime: \(\) => done\.contextHost\.routeB\.get\(\),/g,
      ),
    ).toHaveLength(1);
    // Each assembly hands the composition's getter on to every owner that reads it.
    const connector = await readFile(connectorAssemblySource, "utf8");
    const configuration = await readFile(configurationAssemblySource, "utf8");
    expect(
      (connector + configuration).match(
        /summaryFenceRecovery: ports\.summaryFenceRecovery,/g,
      ),
    ).toHaveLength(1);
    expect(
      configuration.match(/routeBRuntime: ports\.routeBRuntime,/g),
    ).toHaveLength(2);
  });

  it("reads the controller for the E2E context fixture at the start of the call", async () => {
    // The fixture moved to apps/desktop/dev/fixture.ts; main lends it the same
    // owners by reference and the call still reads the cell at its start.
    const { flat } = await read();
    const fixture = (await readFile(fixtureSource, "utf8")).replace(
      /\s+/g,
      " ",
    );
    expect(flat).toContain(
      " taskOwner: done.taskOwner, contextHost: done.contextHost, contextModel: base.contextModel, }",
    );
    expect(fixture).toContain(
      'const task = taskOf(taskOwner, taskId); const controller = contextHost.controller.get(); if (!task || task.provider !== "chatgpt" || !controller) { return { error: "CONTEXT_FIXTURE_UNAVAILABLE" }; }',
    );
  });

  it("serves the model endpoint from the runtime read at call time", async () => {
    const { flat } = await read();
    expect(flat).toContain(
      "routeBTurn: () => routeBModelTurnHandler( () => done.contextHost.routeB.get()?.endpoint ?? null, ),",
    );
    expect(flat).toContain(
      "routeBCompaction: () => routeBModelCompactionHandler( () => done.contextHost.routeB.get()?.endpoint ?? null, ),",
    );
  });

  it("takes the runtime once at Quit, clears it, and closes it before the relay", async () => {
    const { flat } = await read();
    expect(flat).toContain(
      " routeB: done.contextHost.routeB, relay: done.bridge.relay,",
    );
    expect((await readFile(quitSource, "utf8")).replace(/\s+/g, " ")).toContain(
      "takeRouteB: () => { const routeB = ports.routeB.get(); ports.routeB.set(null); return routeB; },",
    );
    const collect = (await readFile(collectSource, "utf8")).replace(
      /\s+/g,
      " ",
    );
    expect(collect).toContain(
      'const routeB = ports.takeRouteB(); if (routeB) closers.push({ name: "route-b", close: () => routeB.close() }); const relay = ports.takeRelay();',
    );
  });
});
