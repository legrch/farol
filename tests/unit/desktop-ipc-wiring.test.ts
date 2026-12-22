import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep, lends } from "../support/composition";

// The IPC table lives in apps/desktop/shell/ipc.ts and is tested there with a
// recording ipcMain and injected ports. Nothing else checks which main-process
// state each port reads or writes, so a swapped getter or setter would pass
// every other test. This asserts the wiring as text; it executes nothing from
// main.ts.

const factorySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/shell/ipc.ts",
);

async function wrapper(): Promise<{ source: string; body: string }> {
  const source = composition("status");
  const header = "function installIpc(): void {";
  const begin = source.indexOf(header);
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = source
    .slice(begin, source.indexOf("\n}\n", begin) + 2)
    .replace(/\s+/g, " ");
  return { source, body };
}

describe("IPC table wiring in main", () => {
  it("lends each cell as a late getter", async () => {
    const { body } = await wrapper();
    // The launch check's presentation is a host cell: only its getter is lent.
    expect(body).toContain(
      " startupConnectionChecking: cells.connector.startupChecking.get,",
    );
    for (const name of [
      "window",
      "configuration",
      "desktopGoCore",
      "runtime",
      "section",
      "setupOpen",
      "shellOverlay",
      "selectedTaskId",
      "chatGptRoute",
    ] as const)
      expect(body).toContain(lends(name));
  });

  it("gives the one assignment the setter of the cell it names", async () => {
    const { body } = await wrapper();
    expect(body).toContain(
      "setNavigationShortcuts: cells.surface.navigationShortcuts.set,",
    );
    // Exactly this one cell is assigned by the table, and no other.
    expect(body.match(/\.set\b/g)).toHaveLength(1);
    expect(body).not.toMatch(/\(value\) =>/);
  });

  it("shares each owner and helper by reference", async () => {
    const { body } = await wrapper();
    for (const lent of [
      "ipcMain",
      "updatesPanel: done.updatesPanel",
      "installedUpdates: done.installedUpdates",
      "desktopAdmission: done.desktopAdmission",
      "windowMode",
      "UPDATES_PANEL_SIZE",
      "selectedVisibleTestPlacement: done.selectedVisibleTestPlacement",
      "operationsStore: done.operationsStore",
      "runSelfTestCommand",
      "bootstrap",
      "runtimeJson",
      "configureProduct: later.configureProduct",
      "configurationFailure: base.configurationFailure",
      "readChatHistoryView",
      "readRetiredRepliesView",
      "runProductTaskCommand: done.runProductTaskCommand",
      "taskFailure: done.taskFailure",
      "installApplicationMenu: done.installApplicationMenu",
      "controlSchema",
      "runContextFixtureControl",
      "expectedTasks",
      "taskSurfaceFailures: cells.views.taskSurfaceFailures",
      "pendingComputer: cells.views.pendingComputer",
      "liveTaskRoutes: done.liveTaskRoutes",
      "applyRendererLayout: done.applyRendererLayout",
    ])
      expect(body).toContain(` ${lent},`);
    expect(body).toContain(
      "connectionAdmissionInProgress: connectorHost.connectionAdmissionInProgress,",
    );
    expect(body).toContain(
      " installedUpdateCommandSchema: InstalledUpdateCommandSchema,",
    );
  });

  it("does not lend the sender-trust predicate or the channel names", async () => {
    const { body } = await wrapper();
    // The predicate and the names are imported where the handlers are, so no
    // caller can swap the check a handler makes.
    expect(body).not.toContain("isTrustedIpcSender");
    expect(body).not.toContain("channels");
    expect(everyStep()).not.toContain("isTrustedIpcSender");
    const factory = await readFile(factorySource, "utf8");
    expect(factory).toContain(
      'import { isTrustedIpcSender } from "../../../src/apps/desktop/ipc-sender";',
    );
    expect(factory).toContain(
      'import { channels } from "../../../src/pkg/ipc/channels";',
    );
  });

  it("keeps only a thin wrapper that installs once at the same call site", async () => {
    const { body } = await wrapper();
    expect(body.startsWith("function installIpc(): void { createIpc({")).toBe(
      true,
    );
    expect(body.endsWith("}).install(); }")).toBe(true);
    expect(everyStep().match(/\ndone\.installIpc\(\);\n/g)).toHaveLength(1);
  });

  it("leaves none of the registrations behind", async () => {
    const source = everyStep();
    expect(source).not.toContain("ipcMain.on(");
    expect(source).not.toContain("ipcMain.handle(");
    for (const fragment of [
      "IPC_SENDER_DENIED",
      "SELF_TEST_UNAVAILABLE",
      "CONTROL_NOT_PENDING",
      "DESKTOP_UPDATES_PRESENTATION_FAILED",
    ])
      expect(source).not.toContain(fragment);
  });
});
