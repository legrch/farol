import { describe, expect, it } from "vitest";
import { composition } from "../support/composition";

// The order in which the shell is presented: nothing else reads it, so a step
// moved above another would pass every other test. Text only.

describe("presentation order in main", () => {
  it("installs the IPC and menus, starts the local runtime, then opens the window", () => {
    const source = composition("window/present").replace(/\s+/g, " ");
    const steps = [
      "applyStartupEntry(cells.surface, entry);",
      "await holdStartup(",
      "proceed();",
      "done.installIpc();",
      "done.installApplicationMenu();",
      "await attachMenuBar(",
      'await runDesktopStartupBoundary("local-runtime", done.startRuntime);',
      "proceed();",
      'await runDesktopStartupBoundary("main-window", done.ensureWindow);',
    ];
    let from = 0;
    for (const step of steps) {
      const at = source.indexOf(step, from);
      expect(at, step).toBeGreaterThanOrEqual(from);
      from = at + step.length;
    }
  });
});
