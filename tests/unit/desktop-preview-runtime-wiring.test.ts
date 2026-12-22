import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";

// The preview runtime child lives in apps/desktop/runtime/host.ts and is tested
// there with injected ports. Nothing else checks which main-process state each
// port reads or writes, so a swapped getter or setter would pass every other
// test. This asserts the wiring as text; it executes nothing from main.ts.

const mainSource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/main.ts",
);
const assemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/runtime/assembly.ts",
);

// `source` is main, `owner` the assembly, `body` the builder there and `lent`
// what main hands the assembly, which spreads it into the host.
async function factoryBody() {
  const source = await readFile(mainSource, "utf8");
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
  it("lends the stopping flag as a late getter and keeps every let declared", async () => {
    const { source, owner, body, lent } = await factoryBody();
    expect(body).toContain("{ ...ports, readySchema,");
    expect(lent).toContain("runtimeStopping: () => runtimeStopping,");
    // The lets stay declared in main: Quit, status and support read them too.
    for (const declaration of [
      "let runtime: RuntimeReady | null = null;",
      'let runtimeState: "starting" | "ready" | "offline" | "failed" = "starting";',
      "let runtimeError: string | null = null;",
      "let runtimeStopping = false;",
      "const taskState = taskCells();",
    ])
      expect(source).toContain(declaration);
    expect(owner).toContain("let previewRuntimeCache");
  });

  it("gives each setter an assignment to the let it names", async () => {
    const { lent } = await factoryBody();
    for (const [setter, name] of Object.entries({
      setRuntimeStopping: "runtimeStopping",
      setRuntime: "runtime",
      setRuntimeState: "runtimeState",
      setRuntimeError: "runtimeError",
    }))
      expect(lent).toContain(`${setter}: (value) => { ${name} = value; },`);
    expect(lent).toContain(
      " setTaskCountsBeforeRuntimeExit: taskState.countsBeforeRuntimeExit.set,",
    );
    // Exactly these four lets are assigned by the runtime, and no other.
    expect(lent.match(/\(value\) => \{/g)).toHaveLength(4);
  });

  it("owns the child and its generation in the factory, not in main", async () => {
    const { source, owner } = await factoryBody();
    expect(source + owner).not.toMatch(/\blet runtimeChild\b/);
    expect(source + owner).not.toMatch(/\blet localRuntimeGeneration\b/);
  });

  it("shares each const owner and main helper by reference", async () => {
    const { source, lent } = await factoryBody();
    for (const name of [
      "desktopAdmission",
      "ownedLocalRuntimes",
      "installedUpdates",
      "activeDesktopIdentity",
      "demoMode",
      "expectedTasks",
      "streamControllers",
      "pendingComputer",
      "taskSurfaceFailures",
      "stopStreams",
      "disposeTaskViews",
      "publishRuntimeStatus",
    ]) {
      expect(lent).toContain(` ${name},`);
      // A shared owner must stay a const or a function, not become a lent `let`.
      expect(source).not.toMatch(new RegExp(`\\nlet ${name}\\b`));
    }
    expect(source).toContain(
      "const ownedLocalRuntimes = new Map<LocalRuntimeLifetime, string>();",
    );
  });

  it("launches from the factory file, not through a port or from main", async () => {
    const { source, owner, lent } = await factoryBody();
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
    expect(source).toContain(
      'await runDesktopStartupBoundary("local-runtime", startRuntime);',
    );
  });

  it("leaves none of the moved bodies behind", async () => {
    const { source, owner } = await factoryBody();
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
