import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, entry, everyStep, lends } from "../support/composition";

// The single-instance host lives in apps/desktop/host/instance/instance.ts and is tested
// there with injected ports. Nothing else checks which main-process state each
// port reads, or that the lock request still runs where it must, so a swapped
// getter or a lock moved into a function would pass every other test. This
// asserts the wiring as text; it executes nothing from the composition.

const factorySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/host/instance/instance.ts",
);

const primarySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/host/startup/primary.ts",
);

async function factoryBody(): Promise<{ source: string; body: string }> {
  const source = composition("window/status");
  const header = "function instance() {";
  const begin = source.indexOf(header);
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = source
    .slice(begin, source.indexOf("\n}\n", begin) + 2)
    .replace(/\s+/g, " ");
  return { source, body };
}

const stateSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/host/state.ts",
);

describe("single-instance host wiring in main", () => {
  it("lends each cell as a late getter", async () => {
    const { source, body } = await factoryBody();
    for (const name of ["runtimeStopping", "runtimeState", "window"] as const)
      expect(body).toContain(lends(name));
    // Quit, status and startup read the same cells.
    const state = await readFile(stateSource, "utf8");
    for (const declaration of [
      "stopping: createCell(false),",
      'state: createCell<"starting" | "ready">("starting"),',
      "window: createCell<BrowserWindow | null>(null),",
    ])
      expect(state).toContain(declaration);
    expect(source).toContain("let instanceCache");
  });

  it("assigns no main variable from the host", async () => {
    const { body } = await factoryBody();
    // Every port is a getter or a shared owner; the host never writes back.
    expect(body).not.toMatch(/\(value\) =>/);
    expect(body).not.toMatch(/ set[A-Z]\w*:/);
  });

  it("shares each owner and helper by reference", async () => {
    const { source, body } = await factoryBody();
    for (const lent of [
      "app",
      "desktopAdmission: done.desktopAdmission",
      "launchIdentity",
      "instanceRequest",
      "primaryStartup: done.primaryStartup",
      "taskViewKinds: cells.views.taskViewKinds",
      "expectedTasks",
      "ensureWindow: done.ensureWindow",
      "recoverWindowOpenFailure: done.recoverWindowOpenFailure",
      "writeInstanceAcknowledgement",
      "waitForInstanceAcknowledgement",
      "foreignAcknowledgementCount",
    ])
      expect(body).toContain(` ${lent},`);
    expect(source).toMatch(
      /\n {2}instanceRequest,\n\} = base\.environment;|\n {2}instanceRequest,\n[^}]*\} = base\.environment;/,
    );
    expect(composition("shell")).toContain(
      "const primaryStartup = new PrimaryStartup();",
    );
    expect(await readFile(stateSource, "utf8")).toContain(
      'taskViewKinds: new Map<string, "runtime" | "chatgpt">(),',
    );
    expect(body).toContain(" stderr: process.stderr,");
  });

  it("requests the lock at the top level of main, after the host is built", () => {
    const main = entry();
    const lock =
      "\nhost.run(app.requestSingleInstanceLock(environment.instanceRequest));\n";
    // Column zero, so it runs when main.ts is imported and not from a function.
    expect(main.split(lock)).toHaveLength(2);
    expect(main.indexOf(lock)).toBeGreaterThan(
      main.indexOf("\nconst host = composeDesktopHost({"),
    );
    // Nothing else in the composition requests or builds the lock.
    expect(everyStep().match(/requestSingleInstanceLock/g)).toHaveLength(1);
  });

  it("hands the lock answer to the primary startup", () => {
    const host = composition("host").replace(/\s+/g, " ");
    expect(host).toContain(
      "run(primaryInstanceLock: boolean): void { runDesktop(base, done, primaryInstanceLock); },",
    );
    expect(host).toMatch(
      /runPrimaryStartup\(\{ primaryInstanceLock, runtimeEnvironment, process, app, dialog, startupStage: done\.startupStage, instance: done\.instance, initialize: \(\) => \{ const quitSignals = createGracefulQuitSignals\(\{ signals: process, watchLauncher, launcherGone: cells\.quit\.launcherGone,/u,
    );
    expect(host).toContain(
      "cells.quit.launcherTimeout(() => terminateNow(process, app))",
    );
    expect(host).toContain('process.once("exit", quitSignals.dispose)');
    expect(host).toContain(
      "return startDesktop(base, done, quitSignals, () => primaryInstanceLock);",
    );
    // The stage, refusal and result handling live in the primary startup host.
    const source = everyStep();
    for (const fragment of [
      "startupStage(primaryInstanceLock",
      "devReopenPrimaryRefused",
      "terminateDesktopStartup",
      "PRIMARY_STARTUP_INCOMPLETE",
      "startup-complete",
    ])
      expect(source).not.toContain(fragment);
  });

  it("registers the second-instance listener where main always did", async () => {
    const source = composition("startup");
    const main = source.slice(
      source.indexOf("\nexport async function startDesktop("),
    );
    const listen = main.indexOf(
      "\ndone.instance().listenForSecondInstance();\n",
    );
    expect(listen).toBeGreaterThanOrEqual(0);
    const trace = main.indexOf("traceStartupQuit({");
    expect(trace).toBeGreaterThanOrEqual(0);
    expect(trace).toBeLessThan(listen);
    expect(
      await readFile(
        path.resolve(
          import.meta.dirname,
          "../../apps/desktop/host/quit/listen.ts",
        ),
        "utf8",
      ),
    ).toContain('prependListener("before-quit"');
    expect(listen).toBeLessThan(main.indexOf("await admitBehindSplash({"));
    expect(everyStep().match(/listenForSecondInstance/g)).toHaveLength(1);
    expect(everyStep()).not.toContain('"second-instance"');
  });

  it("keeps no readiness wrapper and lets the primary startup read the host", async () => {
    const source = everyStep();
    expect(source).not.toContain("function isPrimaryReady");
    expect(source).not.toContain("isPrimaryReady()");
    expect(source).toContain(
      'import { createInstance } from "../../host/instance/instance";',
    );
    const primary = await readFile(primarySource, "utf8");
    expect(primary).toContain(
      '`${secondInstanceResultPrefix}${ports.instance().isStartupComplete() ? "primary-started" : "reopen-failed"}\\n`',
    );
  });

  it("owns the result prefixes in the factory file, not in main", async () => {
    const source = everyStep();
    const factory = await readFile(factorySource, "utf8");
    expect(factory).toContain(
      'export const secondInstanceResultPrefix = "FAROL_SECOND_INSTANCE_RESULT:";',
    );
    expect(factory).toContain('"FAROL_SECOND_INSTANCE_ACK_FAILED:"');
    expect(source).not.toContain("FAROL_SECOND_INSTANCE_RESULT");
    expect(source).not.toContain("FAROL_SECOND_INSTANCE_ACK_FAILED");
    expect(source).not.toContain("secondInstanceAcknowledgementPrefix");
  });

  it("leaves none of the moved bodies behind", () => {
    const source = everyStep();
    for (const fragment of [
      "function handleSecondInstance",
      "decideSecondInstance",
      "acknowledgementFailureCode",
      "secondInstanceRefusalMessage",
      "sameLaunchIdentity",
      "primaryStartupReady",
      "releaseSingleInstanceLock",
      "Quit/update owns admission",
    ])
      expect(source).not.toContain(fragment);
  });
});
