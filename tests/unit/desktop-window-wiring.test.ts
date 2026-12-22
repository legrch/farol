import { expect, it } from "vitest";
import { composition, everyStep } from "../support/composition";

function call(source: string, signature: string) {
  const begin = source.indexOf(signature);
  expect(begin).toBeGreaterThanOrEqual(0);
  return source.slice(begin, source.indexOf("\n});\n", begin) + 4);
}

it("lends current window/runtime state to both window adapters", () => {
  const source = composition("views");
  const state = source.slice(
    source.indexOf("const windowState = desktopWindowState({"),
    source.indexOf("const windowSurfaces ="),
  );
  for (const [name, owner] of [
    ["window", "view.window"],
    ["windowPresentationReady", "view.presentationReady"],
    ["runtime", "run.ready"],
    ["runtimeState", "run.state"],
    ["selectedTaskId", "surface.selectedTaskId"],
    ["browserHomeSurfaceOpen", "surface.browserHomeOpen"],
  ] as const)
    expect(state).toContain(` ${name}: cells.${owner}.get,`);
  const flatState = state.replace(/\s+/g, " ");
  for (const name of ["quitInProgress", "installedUpdateAdmission"])
    expect(flatState).toContain(
      `${name}: () => done.desktopAdmission.${name},`,
    );
  for (const [setter, owner] of [
    ["setWindow", "view.window"],
    ["setWindowPresentationReady", "view.presentationReady"],
    ["setBrowserHomeSurfaceOpen", "surface.browserHomeOpen"],
  ] as const)
    expect(state).toContain(` ${setter}: cells.${owner}.set,`);
  const surfaces = call(source, "const windowSurfaces = taskSurfaces({");
  const window = call(source, "const mainWindows = mainWindow({");
  for (const body of [surfaces, window])
    expect(body).toContain("state: windowState,");
  for (const lent of [
    "WebContentsView",
    "taskViews",
    "taskViewKinds",
    "nativeViewVisibility",
    "streamControllers",
    "taskSurfaceFailures",
    "pendingComputer",
    "session",
    "runtimeBase: later.runtimeBase",
    "currentSurfaceLayout: done.currentSurfaceLayout",
    "applyLayout: done.applyLayout",
    "handleShortcut: done.handleShortcut",
    "preventEmbeddedWindowDrag",
    "operationsStore: done.operationsStore",
    "fetch",
    "runtimePartition: activeDesktopIdentity.runtimePartition",
    "signInSurfaceId: base.signInSurfaceId",
  ])
    expect(surfaces).toContain(`\n  ${lent},\n`);
  for (const lent of [
    "BrowserWindow",
    "pendingComputer",
    "taskSurfaceFailures",
    "nativeViewVisibility",
    "managedChatGptRoutes: done.managedChatGptRoutes",
    "liveTaskRoutes: done.liveTaskRoutes",
    "handleShortcut: done.handleShortcut",
    "applyLayout: done.applyLayout",
    "focusForLayoutAfterRendererCommit: done.focusForLayoutAfterRendererCommit",
    "openLiveTaskSurface: done.openLiveTaskSurface",
    "closeStartupSplash: done.closeStartupSplash",
    "surfaces: windowSurfaces",
    "coordinator: windowOpenCoordinator",
    "aboutPanel: done.openedAboutPanel",
    "updatesPanel: () => done.updatesPanel",
  ])
    expect(window).toContain(`\n  ${lent},\n`);
});

it("constructs after the task maps and defers navigation's earlier surface callback", () => {
  const views = composition("views");
  const collections = views.indexOf("} = cells.views;");
  expect(collections).toBeGreaterThanOrEqual(0);
  expect(
    views.indexOf("const windowSurfaces = taskSurfaces({"),
  ).toBeGreaterThan(collections);
  expect(call(composition("navigation"), "return surfaceNavigation({")).toMatch(
    /attachTaskView: \(taskId, view, bounds\) =>\s+later\.attachTaskView\(taskId, view, bounds\)/,
  );
  expect(composition("host").replace(/\s+/g, " ")).toContain(
    "attachTaskView: (taskId, view, bounds) => views.attachTaskView(taskId, view, bounds),",
  );
  const source = everyStep();
  for (const name of [
    "currentWindowState",
    "publishWindowState",
    "createWindow",
    "selectedVisibleTestPlacement",
    "chatGptWindowPresentation",
    "chatGptWindowPresentationOption",
    "revealWindow",
    "reconcileVisibleTestDisplay",
    "recoverWindowOpenFailure",
    "ensureWindow",
    "reopenWindow",
    "attachTaskView",
    "attachTaskViews",
    "detachTaskViews",
    "liveChatGptSurfaceFactory",
    "signInChatGptSurfaceFactory",
    "disposeTaskView",
    "disposeTaskViews",
    "stopStreams",
    "publishTaskSurfaceStatus",
    "failTaskSurface",
    "partitionName",
    "installNetworkFence",
    "createTaskViews",
    "consumeSse",
  ]) {
    expect(source).not.toMatch(new RegExp(`\\n(?:async )?function ${name}\\(`));
  }
});
