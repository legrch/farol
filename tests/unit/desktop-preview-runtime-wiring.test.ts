import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep } from "../support/composition";

// The preview runtime child lives in apps/desktop/runtime/host.ts and is tested
// there with injected ports. Nothing else checks which main-process state each
// port reads or writes, so a swapped getter or setter would pass every other
// test. This asserts the wiring as text; it executes nothing from the composition.

const assemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/runtime/assembly.ts",
);

// `source` is main, `owner` the assembly, `body` the builder there and `lent`
// what main hands the assembly, which spreads it into the host.
async function factoryBody() {
  const source = composition("views");
  const owner = await readFile(assemblySource, "utf8");
  const begin = owner.indexOf("function previewRuntime() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = owner
    .slice(begin, owner.indexOf("\n  }\n", begin) + 4)
    .replace(/\s+/g, " ");
  const from = source.indexOf("assemblePreviewRuntime({");
  expect(from).toBeGreaterThanOrEqual(0);
  const lent = source
    .slice(from, source.indexOf("\n});\n", from) + 4)
    .replace(/\s+/g, " ");
  return { source, owner, body, lent };
}

describe("preview runtime wiring in main", () => {
  it("lends the stopping flag as a late getter", async () => {
    const { owner, body, lent } = await factoryBody();
    expect(body).toContain("{ ...ports, readySchema,");
    expect(lent).toContain("runtimeStopping: cells.run.stopping.get,");
    // Quit, status and support read the same cells.
    const state = await readFile(
      path.resolve(import.meta.dirname, "../../apps/desktop/host/state.ts"),
      "utf8",
    );
    for (const declaration of [
      "ready: createCell<RuntimeReady | null>(null),",
      'state: createCell<"starting" | "ready" | "offline" | "failed">("starting"),',
      "error: createCell<string | null>(null),",
      "stopping: createCell(false),",
      "taskState: taskCells(),",
    ])
      expect(state).toContain(declaration);
    expect(owner).toContain("let previewRuntimeCache");
  });

  it("gives each setter the cell it names", async () => {
    const { lent } = await factoryBody();
    for (const [setter, cell] of Object.entries({
      setRuntimeStopping: "run.stopping",
      setRuntime: "run.ready",
      setRuntimeState: "run.state",
      setRuntimeError: "run.error",
      setTaskCountsBeforeRuntimeExit: "taskState.countsBeforeRuntimeExit",
    }))
      expect(lent).toContain(` ${setter}: cells.${cell}.set,`);
    // Exactly these five cells are written by the runtime, and no other.
    expect(lent.match(/\.set\b/g)).toHaveLength(5);
    expect(lent).not.toMatch(/\(value\) =>/);
  });

  it("owns the child and its generation in the factory, not in main", async () => {
    const { owner } = await factoryBody();
    const source = everyStep();
    expect(source + owner).not.toMatch(/\blet runtimeChild\b/);
    expect(source + owner).not.toMatch(/\blet localRuntimeGeneration\b/);
  });

  it("shares each owner and helper by reference", async () => {
    const { lent } = await factoryBody();
    for (const name of [
      "desktopAdmission: done.desktopAdmission",
      "ownedLocalRuntimes: cells.run.owned",
      "installedUpdates: done.installedUpdates",
      "activeDesktopIdentity",
      "demoMode",
      "expectedTasks",
      "streamControllers",
      "pendingComputer",
      "taskSurfaceFailures",
      "stopStreams: windowSurfaces.stopStreams",
      "disposeTaskViews: windowSurfaces.disposeTaskViews",
      "publishRuntimeStatus: later.publishRuntimeStatus",
    ])
      expect(lent).toContain(` ${name},`);
    expect(
      await readFile(
        path.resolve(import.meta.dirname, "../../apps/desktop/host/state.ts"),
        "utf8",
      ),
    ).toContain("owned: new Map<LocalRuntimeLifetime, string>(),");
  });

  it("launches from the factory file, not through a port or from main", async () => {
    const { owner, lent } = await factoryBody();
    const source = everyStep();
    const host = await readFile(
      path.resolve(import.meta.dirname, "../../apps/desktop/runtime/host.ts"),
      "utf8",
    );
    // The runtime launch inventory only sees a launcher imported where it is
    // called, so the one `spawn` stays imported in the file that calls it.
    expect(host).toContain(
      'import { spawn, type ChildProcess } from "node:child_process";',
    );
    expect(host).toContain("const child = spawn(");
    expect(lent).not.toContain(" spawn,");
    expect(source + owner).not.toContain("node:child_process");
  });

  it("reads the real clock, environment and arguments", async () => {
    const { body, lent } = await factoryBody();
    expect(body).toContain(
      " readySchema, observeLocalRuntime, setTimeout, clearTimeout, }",
    );
    expect(lent).toContain(" env: process.env, argv: process.argv,");
  });

  it("keeps only a thin wrapper, reaching the one lazily built instance", async () => {
    const { source, owner } = await factoryBody();
    expect(owner).toContain(
      "startRuntime(): Promise<void> {\n      return previewRuntime().start();\n    },",
    );
    expect(source).toContain(
      "const { startRuntime } = assemblePreviewRuntime(",
    );
    // The one remaining caller still reaches it by the same name.
    expect(composition("present")).toContain(
      'await runDesktopStartupBoundary("local-runtime", done.startRuntime);',
    );
  });

  it("leaves none of the moved bodies behind", async () => {
    const { owner } = await factoryBody();
    const source = everyStep();
    for (const fragment of [
      "function handleRuntimeExit",
      "LOCAL_RUNTIME_ALREADY_OWNED",
      "RUNTIME_START_TIMEOUT",
      "RUNTIME_PROCESS_NOT_STARTED",
      "RUNTIME_IDENTITY_MISMATCH",
      "RUNTIME_TASK_MANIFEST_MISMATCH",
      "RUNTIME_PROCESS_EXITED",
      "FAROL_PREVIEW_SCENARIO",
      "ELECTRON_RUN_AS_NODE",
    ])
      expect(source + owner).not.toContain(fragment);
  });
});
