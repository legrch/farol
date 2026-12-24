import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition } from "../support/composition";

// The caller relay lives in apps/desktop/runtime/bridge.ts and is tested there
// with injected ports.
// Nothing else checks which main-process state each port reads, or that every
// reader in main still reads the owner's cell at the place it always did, so a
// swapped getter or a reader left on a stale copy would pass every other test.
// This asserts the composition as text; it executes nothing from it.

const collectSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/host/collect.ts",
);
const quitSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/host/quit.ts",
);
const launchSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/launch.ts",
);

const contextSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/task/context.ts",
);

async function read(): Promise<{ source: string; block: string }> {
  const source = composition("services");
  const begin = source.indexOf("\nconst bridge = createBridge({");
  expect(begin).toBeGreaterThanOrEqual(0);
  const block = source
    .slice(begin, source.indexOf("\n});\n", begin) + 4)
    .replace(/\s+/g, " ");
  return { source, block };
}

describe("relay wiring in main", () => {
  it("shares each const owner and helper by reference, assigning nothing back", async () => {
    const { block } = await read();
    for (const name of [
      "statePaths",
      "isolatedE2EHome",
      "startCodexCallerRelay",
    ])
      expect(block).toContain(` ${name},`);
    expect(block).not.toMatch(/\(value\) =>/);
    expect(block).not.toMatch(/ set[A-Z]\w*:/);
  });

  it("declares no relay handle and keeps no initializer", async () => {
    const source =
      composition("services") + (await readFile(launchSource, "utf8"));
    expect(source).not.toMatch(/\bcallerRelayRuntime\b/);
    expect(source).not.toMatch(/\bcallerRelayDirectoryWitness\b/);
    expect(source).not.toContain("function initializeCallerRelay");
    expect(source).toContain("const bridge = createBridge({");
  });

  it("creates the owner once, in the services step, before startup", async () => {
    const { source } = await read();
    const host = composition("host");
    expect(host.indexOf("composeServices(")).toBeLessThan(
      host.indexOf("composeViews("),
    );
    expect(source.match(/createBridge\(/g)).toHaveLength(1);
  });

  it("reads the directory witness through its cell for the E2E readback only", async () => {
    const { source } = await read();
    expect(source).toContain(
      "exposeRelayDirectory(app, process.env, () => bridge.directoryWitness.get());",
    );
    expect(source.match(/directoryWitness/g)).toHaveLength(1);
  });

  it("starts the relay between context recovery and Route B", async () => {
    const code = composition("recover")
      .replace(/^\s*\/\/.*$/gm, "")
      .replace(/\s+/g, " ");
    expect(code).toContain(
      'await runDesktopStartupBoundary("context", async () => { await recoverEngineContext(done, proceed); await startModelRoute(done, process.env, proceed); });',
    );
    const source = await readFile(launchSource, "utf8");
    const flat = source.replace(/\s+/g, " ");
    expect(flat).toContain(
      "await done.bridge.initializeCallerRelay(); proceed(); await startRouteRuntime(done); }",
    );
    expect(flat).toContain(
      "): Promise<void> { if (FAROL_MODEL_ENABLED) await done.contextHost.initializeRouteBRuntime(); }",
    );
    expect(source.match(/bridge\.initializeCallerRelay\(/g)).toHaveLength(1);
  });

  it("hands Route B the relay read once, before the start", async () => {
    // The composition lends the relay as a getter on its cell; the Route B
    // start in the context owner reads it once, before the start.
    expect(composition("host")).toContain(
      "callerRelay: () => services.bridge.relay.get(),",
    );
    expect(composition("tasks")).toContain("callerRelay: later.callerRelay,");
    const context = await readFile(contextSource, "utf8");
    expect(context.replace(/\s+/g, " ")).toContain(
      "if (!contextController.get() || routeBRuntime.get()) return; const relay = callerRelay(); try { routeBRuntime.set( await startRouteBRuntime({ owner: routeTurnOwner(), surfaces: routeBTaskSurfaces, ready: writable, compaction, ...(relay ? { relay } : {}), }), );",
    );
  });

  it("clears the relay as Quit collects it, after Route B", async () => {
    const collect = (await readFile(collectSource, "utf8")).replace(
      /\s+/g,
      " ",
    );
    expect(collect).toContain(
      'const relay = ports.takeRelay(); if (relay) closers.push({ name: "caller-relay", close: () => relay.close() });',
    );
    // The composition lends the relay's own cell to Quit, whose take reads it
    // once and clears it in the same step.
    expect(composition("quit")).toContain("relay: done.bridge.relay,\n");
    expect((await readFile(quitSource, "utf8")).replace(/\s+/g, " ")).toContain(
      "takeRelay: () => { const relay = ports.relay.get(); ports.relay.set(null); return relay; },",
    );
    expect(collect.indexOf('name: "route-b"')).toBeLessThan(
      collect.indexOf("const relay = ports.takeRelay();"),
    );
  });
});
