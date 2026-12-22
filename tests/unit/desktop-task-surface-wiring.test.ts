import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";

// The live-task surface helpers live in apps/desktop/task/surface.ts and are
// tested there with injected ports. Nothing else checks which main-process
// state each port reads, so a swapped getter would pass every other test. This
// asserts the wiring as text; it executes nothing from main.ts.

const mainSource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/main.ts",
);
const assemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/assembly.ts",
);

// `source` is main, `owner` the assembly, `body` the builder there and `lent`
// what main hands the assembly.
async function factoryBody() {
  const source = await readFile(mainSource, "utf8");
  const owner = await readFile(assemblySource, "utf8");
  const begin = owner.indexOf("function taskSurface() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = owner
    .slice(begin, owner.indexOf("\n  }\n", begin) + 4)
    .replace(/\s+/g, " ");
  const from = source.indexOf("} = assembleTasks({");
  expect(from).toBeGreaterThanOrEqual(0);
  const lent = source
    .slice(from, source.indexOf("\n});\n", from) + 4)
    .replace(/\s+/g, " ");
  return { source, owner, body, lent };
}

describe("task surface wiring in main", () => {
  it("publishes every rollback of the live task registry", async () => {
    const { owner } = await factoryBody();
    expect(owner).toContain(
      "liveTaskRegistry.onRollback(() => publishTasksState());",
    );
  });

  it("lends the window as a late getter and the demo flag by value", async () => {
    const { source, owner, body, lent } = await factoryBody();
    expect(lent).toContain(" window: () => window,");
    expect(body).toContain("currentWindow: window,");
    // The let stays declared in main: its other readers are untouched.
    expect(source).toContain("let window: BrowserWindow | null = null;");
    expect(owner).toContain("let taskSurfaceCache");
    // The flag is a const fixed at launch, so the value is the owner.
    expect(lent).toContain(" demoMode,");
    expect(body).toContain(" demoMode,");
    expect(source).toMatch(
      /\nconst \{[^}]*\bdemoMode,[^}]*\} = readDesktopEnvironment\(/,
    );
  });

  it("shares each const owner and main helper by reference", async () => {
    const { source, owner, body, lent } = await factoryBody();
    for (const name of [
      "channels",
      "liveTaskRegistry",
      "liveTaskRoutes",
      "persistLiveTaskState",
    ]) {
      expect(body).toContain(` ${name},`);
      // A shared owner must stay a const or a function, not become a lent `let`.
      expect(owner).not.toMatch(new RegExp(`\\blet ${name}\\b`));
    }
    // Declared later in main: a function there, read when the surface is built.
    for (const [port, taken, given] of [
      [
        "desktopAdmission",
        "ports.desktopAdmission()",
        "() => desktopAdmission",
      ],
      [
        "taskSurfaceFailures",
        "ports.taskSurfaceFailures()",
        "() => taskSurfaceFailures",
      ],
      [
        "publishTaskSurfaceStatus",
        "ports.publishTaskSurfaceStatus",
        "(status) => publishTaskSurfaceStatus(status)",
      ],
      ["applyLayout", "ports.applyLayout", "() => applyLayout()"],
      [
        "focusForLayoutAfterRendererCommit",
        "ports.focusForLayoutAfterRendererCommit",
        "() => focusForLayoutAfterRendererCommit()",
      ],
    ]) {
      expect(body).toContain(`${port}: ${taken},`);
      expect(lent).toContain(` ${port}: ${given},`);
      expect(source).not.toMatch(new RegExp(`\\nlet ${port}\\b`));
    }
    expect(body).toContain(
      "parseResult: (candidate) => ProductTaskCommandResultSchema.parse(candidate),",
    );
  });

  it("keeps only thin wrappers, reaching the one lazily built instance", async () => {
    const { source, owner } = await factoryBody();
    const wrapper = (header: string, call: string) => {
      const text = `${header}\n  ${call};\n}\n`.replace(/^(?=.)/gm, "  ");
      expect(owner, header).toContain(text);
    };
    wrapper(
      "function publishTasksState(): void {",
      "taskSurface().publishTasksState()",
    );
    wrapper(
      'function taskFailure(\n  error: Extract<ProductTaskCommandResult, { ok: false }>["error"],\n): ProductTaskCommandResult {',
      "return taskSurface().taskFailure(error)",
    );
    wrapper(
      "function taskSuccess(taskId: string | null): ProductTaskCommandResult {",
      "return taskSurface().taskSuccess(taskId)",
    );
    wrapper(
      "function surfaceLiveTaskPersistenceFailure(taskId: string): void {",
      "taskSurface().surfaceLiveTaskPersistenceFailure(taskId)",
    );
    wrapper(
      'function setLiveTaskLifecycle(\n  taskId: string,\n  lifecycle: ProductTask["lifecycle"],\n): void {',
      "taskSurface().setLiveTaskLifecycle(taskId, lifecycle)",
    );
    wrapper(
      "async function openLiveTaskSurface(taskId: string): Promise<boolean> {",
      "return taskSurface().openLiveTaskSurface(taskId)",
    );
    // None of the moved bodies is left behind.
    for (const fragment of [
      "TASK_SURFACE_UNREACHABLE",
      "const recordSurfaceFailure",
      "ProductTaskCommandResultSchema.parse({",
      "liveTaskRegistry.setLifecycle(",
      "channels.tasksState",
    ]) {
      expect(source).not.toContain(fragment);
      expect(owner).not.toContain(fragment);
    }
  });
});
