import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep } from "../support/composition";

// Surface navigation lives in apps/desktop/shell/navigation.ts and is tested
// there with injected ports. Nothing else checks which cell
// each state accessor and port reads, so a swapped one would pass every other
// test. This asserts the wiring as text; it executes nothing from the composition.

const functions = [
  "publishLayout",
  "publishShellAction",
  "focusForLayoutAfterRendererCommit",
  "requestQuickSwitcher",
  "requestSidebarToggle",
  "handleShortcut",
  "applyRendererLayout",
  "currentSurfaceLayout",
  "applyLayout",
];

describe("surface navigation wiring in main", () => {
  it("lends the state and each port from its own owner", async () => {
    const source = composition("navigation");
    const begin = source.indexOf("return surfaceNavigation({");
    expect(begin).toBeGreaterThanOrEqual(0);
    const body = source.slice(begin, source.indexOf("\n});\n", begin) + 1);
    expect(body).toContain("\n  state: navigationState(cells.surface),\n");
    const state = await readFile(
      path.resolve(import.meta.dirname, "../../apps/desktop/shell/state.ts"),
      "utf8",
    );
    const accessors = state.slice(
      state.indexOf("export function navigationState("),
    );
    for (const [name, cell] of [
      ["section", "section"],
      ["selectedTaskId", "selectedTaskId"],
      ["setupOpen", "setupOpen"],
      ["checkFeedbackVisible", "checkFeedbackVisible"],
      ["sidebarMode", "sidebarMode"],
      ["sidebarWidth", "sidebarWidth"],
      ["shellOverlay", "overlay"],
    ]) {
      expect(accessors).toContain(
        `\n    get ${name}() {\n      return surface.${cell}.get();\n    },\n`,
      );
      expect(accessors).toContain(
        `\n    set ${name}(value) {\n      surface.${cell}.set(value);\n    },\n`,
      );
    }
    // Navigation reads these two and never writes them.
    for (const [name, cell] of [
      ["browserHomeSurfaceOpen", "browserHomeOpen"],
      ["navigationShortcuts", "navigationShortcuts"],
    ]) {
      expect(accessors).toContain(
        `\n    get ${name}() {\n      return surface.${cell}.get();\n    },\n`,
      );
      expect(accessors).not.toContain(`set ${name}(`);
    }
    for (const lent of [
      "window: cells.view.window.get",
      "runtimeState: cells.run.state.get",
      "taskViews: () => cells.views.taskViews",
      "taskViewKinds: () => cells.views.taskViewKinds",
      "nativeViewVisibility: () => cells.views.nativeViewVisibility",
      "quitInProgress: () => done.desktopAdmission.quitInProgress",
      "signInSurfaceId: base.signInSurfaceId",
      "browserPageLost: () => cells.chat.route.get()?.pageLost() ?? false",
      "browserNotice: () => base.pageNotice.current() !== null",
      "liveTaskRoutes: done.liveTaskRoutes",
      "productTasksState: done.productTasksState",
      "openLiveTaskSurface: done.openLiveTaskSurface",
      "requestSettings: later.requestSettings",
    ])
      expect(body).toContain(`\n  ${lent},\n`);
    expect(body.replace(/\s+/g, " ")).toContain(
      "installedUpdateAdmission: () => done.desktopAdmission.installedUpdateAdmission,",
    );
    expect(body).toMatch(
      /attachTaskView: \(taskId, view, bounds\) =>\s+later\.attachTaskView\(taskId, view, bounds\)/,
    );
    expect(body).toMatch(
      /\n {2}compactBrowser: \(\) =>\n {4}compactBrowserSelected\(\{\n {6}environment: runtimeEnvironment,\n {6}demoMode,\n {6}legacySetupTestMode,\n {4}\}\),\n/,
    );
    const host = composition("host").replace(/\s+/g, " ");
    expect(host).toContain(
      "attachTaskView: (taskId, view, bounds) => views.attachTaskView(taskId, view, bounds),",
    );
    expect(host).toContain("requestSettings: shell.requestSettings,");
  });

  it("uses the navigation module's functions, not a local copy", () => {
    // The step hands on exactly what the module builds.
    expect(composition("navigation")).toContain("return surfaceNavigation({");
    const source = everyStep();
    for (const name of [...functions, "focusForLayout", "closeShellOverlay"])
      expect(source).not.toMatch(
        new RegExp(`\\n(?:async )?function ${name}\\(`),
      );
    expect(source).not.toMatch(/\nlet sectionNavigationSequence\b/);
    // The window hands native input to it, and the IPC table the renderer's
    // layout report.
    expect(composition("views")).toContain(
      "\n  handleShortcut: done.handleShortcut,\n",
    );
    expect(composition("status")).toContain(
      "\n    applyRendererLayout: done.applyRendererLayout,\n  }).install();\n",
    );
  });
});
