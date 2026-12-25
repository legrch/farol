import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep } from "../support/composition";

// The context host lives in apps/desktop/task/context.ts and is tested there
// with injected ports. Nothing else checks which main-process state each port
// reads, or that every reader in main still reads the owner's cell at the place
// it always did, so a swapped getter or a reader left on a stale copy would pass
// every other test. This asserts the wiring as text; it executes nothing from
// the composition.

const flatten = (text: string) => text.replace(/\s+/g, " ");
const desktop = (name: string) =>
  readFileSync(
    path.resolve(import.meta.dirname, `../../apps/desktop/${name}.ts`),
    "utf8",
  );

const thread = desktop("task/thread");
const assembly = desktop("task/assembly");
const all = everyStep() + thread + assembly;

describe("context host wiring in main", () => {
  it("lends the task cells as late getters", () => {
    // What a restart may sweep by is the task owner's own answer, over the
    // cells it was lent.
    expect(thread).toContain("tasksLoaded: ports.tasksLoaded,");
    expect(assembly).toContain("tasksLoaded: taskOwner.loaded,");
    expect(assembly).toContain(
      "registry: () => ports.desktopGoCore()?.liveTasks ?? null,",
    );
    expect(composition("tasks")).toContain(
      "desktopGoCore: cells.desk.goCore.get,",
    );
  });

  it("declares none of the handles in main and keeps none of the moved bodies", () => {
    for (const name of [
      "codexContextController",
      "summaryExecutionFence",
      "summaryFenceRecovery",
    ]) {
      expect(all).not.toMatch(new RegExp(`\\blet ${name}\\b`));
      expect(all).not.toMatch(new RegExp(`\\b${name}\\s*=[^=>]`));
    }
    expect(all).not.toMatch(/\bcodexContextController\b/);
    for (const name of [
      "initializeCodexContextController",
      "reconcileContextAfterRestart",
    ])
      expect(all).not.toContain(`function ${name}`);
    expect(all).not.toContain("summary-fence-recovery.json");
    expect(all.match(/createContextHost\(/g)).toHaveLength(1);
  });

  it("reaches Go's context owner and its launch root over the core's one bridge", () => {
    for (const name of ["connectContextSession", "observeLaunch"])
      expect(thread).toContain(`${name}: ports.${name},`);
    const flat = flatten(assembly);
    expect(flat).toContain(
      " connectContextSession: (callbacks) => ports.desktopGoCore()?.connectContextSession(callbacks) ?? null,",
    );
    expect(flat).toContain(
      " observeLaunch: () => ports.desktopGoCore()?.lifetime.observe() ?? null,",
    );
  });

  it("is built after the task owner, before any startup step can run", () => {
    const owner = assembly.indexOf("\n  const taskOwner = ");
    expect(owner).toBeGreaterThanOrEqual(0);
    expect(assembly.indexOf("assembleTaskThread({")).toBeGreaterThan(owner);
    expect(composition("tasks")).toContain("const tasks = assembleTasks({");
    const host = composition("host");
    const composed = host.indexOf("composeTasks(base, authority, {");
    expect(composed).toBeGreaterThanOrEqual(0);
    expect(composed).toBeLessThan(host.indexOf("startDesktop("));
  });

  it("removes a closed task's context through the controller of the moment", () => {
    expect(flatten(thread)).toContain(
      'deleteContext: async (taskId) => { // Without Go\'s context owner nothing shows the context is gone. const controller = await contextHost.contextOfClosedTask(); return controller ? controller.delete(taskId, contextModel) : "failed"; },',
    );
  });

  it("lends the fence recovery to the other owners as a getter on the cell", () => {
    expect(
      everyStep().match(
        /summaryFenceRecovery: \(\) => done\.contextHost\.recovery\.get\(\),/g,
      ),
    ).toHaveLength(1);
    // The assembly hands the composition's getter on to the owner that reads it.
    expect(
      desktop("configuration/assembly").match(
        /summaryFenceRecovery: ports\.summaryFenceRecovery,/g,
      ),
    ).toHaveLength(1);
    expect(desktop("connector/assembly")).not.toContain("summaryFenceRecovery");
  });
});
