import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition } from "../support/composition";

// Which main-process state the task owners read. A swapped getter would pass
// every other test. This asserts the wiring as text; it executes nothing.

const desktop = (name: string) =>
  readFileSync(
    path.resolve(import.meta.dirname, `../../apps/desktop/${name}.ts`),
    "utf8",
  );

const assembly = desktop("task/assembly");

describe("task owner wiring in main", () => {
  it("lends the task cells as late getters", () => {
    expect(assembly).toContain(
      "registry: () => ports.desktopGoCore()?.liveTasks ?? null,",
    );
    expect(composition("tasks")).toContain(
      "desktopGoCore: cells.desk.goCore.get,",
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
});
