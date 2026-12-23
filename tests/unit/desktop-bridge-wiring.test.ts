import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition } from "../support/composition";

// The caller relay and the saved-chat bridge live in
// apps/desktop/runtime/bridge.ts and are tested there with injected ports.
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
const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);
const entrySource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/main.ts",
);
const stopSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/connector/stop.ts",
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

describe("relay and saved-chat bridge wiring in main", () => {
  it("lends each cell as a late getter and copies none", async () => {
    const { block } = await read();
    for (const [port, cell] of [
      ["configuration", "desk.configuration"],
      ["window", "view.window"],
      ["chatGptHomeUrl", "chat.homeUrl"],
      ["chatGptE2eOrigin", "chat.e2eOrigin"],
    ])
      expect(block).toContain(` ${port}: cells.${cell}.get,`);
    // The connector's execution fence lives in the context owner, read through
    // its cell at each use.
    expect(block).toContain(
      " summaryExecutionFence: () => done.contextHost.fence.get(),",
    );
  });

  it("shares each const owner and helper by reference, assigning nothing back", async () => {
    const { block } = await read();
    for (const name of [
      "statePaths",
      "isolatedE2EHome",
      "runtimeEnvironment",
      "activeDesktopIdentity",
      "buildIdentity",
      "startCodexCallerRelay",
      "startSavedChatBridge",
    ])
      expect(block).toContain(` ${name},`);
    expect(block).toContain(
      " createManagedChatGptRoute: done.createManagedChatGptRoute,",
    );
    expect(block).toContain(" env: process.env,");
    expect(block).not.toMatch(/\(value\) =>/);
    expect(block).not.toMatch(/ set[A-Z]\w*:/);
  });

  it("builds the handoff from the private journal, the digester and the canonical URL", async () => {
    const { block } = await read();
    expect(block).toContain(
      " createSavedChatHandoff: parts.createSavedChatHandoff,",
    );
    const entry = (await readFile(entrySource, "utf8")).replace(/\s+/g, " ");
    expect(entry).toContain(
      " createSavedChatHandoff: (root, canonical, browser, approve) => new PersistentChatGptHandoff( new PrivateSavedChatJournal(root, canonical), browser, new Sha256SavedChatDigester(), canonical, approve, ),",
    );
    expect(block).toContain(
      " showMessageBox: (owner, options) => dialog.showMessageBox(owner, options),",
    );
  });

  it("declares no relay or bridge handle and keeps neither initializer", async () => {
    const source = composition("services") + composition("recover");
    expect(source).not.toMatch(/\bcallerRelayRuntime\b/);
    expect(source).not.toMatch(/\bcallerRelayDirectoryWitness\b/);
    // The drain's port keeps its name; the composition owns no variable of it.
    expect(source).not.toMatch(/\n\s*let savedChatBridgeRuntime\b/);
    expect(source).not.toMatch(/\bsavedChatBridgeRuntime\s*=[^=>]/);
    expect(source).not.toContain("function initializeCallerRelay");
    expect(source).not.toContain("function initializeSavedChatBridge");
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

  it("starts the relay, then the bridge, between context recovery and Route B", async () => {
    const source = composition("recover");
    expect(source.replace(/\s+/g, " ")).toContain(
      "await done.contextHost.initializeCodexContextController(); proceed(); await done.contextHost.reconcileContextAfterRestart(); proceed(); await done.bridge.initializeCallerRelay(); proceed(); await done.bridge.initializeSavedChatBridge(); proceed(); await done.contextHost.initializeRouteBRuntime(); });",
    );
    expect(source.match(/bridge\.initializeCallerRelay\(/g)).toHaveLength(1);
    expect(source.match(/bridge\.initializeSavedChatBridge\(/g)).toHaveLength(
      1,
    );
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
      "if (!controller || routeBRuntime.get()) return; const relay = callerRelay(); try { routeBRuntime.set( await startRouteBRuntime({ stateRoot: statePaths().state, owner: routeTurnOwner(), surfaces: routeBTaskSurfaces, ready: writable, compaction: controller.continuity, ...(relay ? { relay } : {}), }), );",
    );
  });

  it("captures the default bridge at stop entry and clears only the one it closed", async () => {
    // The stop lives in the connector module; it reads the bridge's own cell,
    // which main lends by reference, at the same two places as before.
    const stop = (await readFile(stopSource, "utf8")).replace(/\s+/g, " ");
    expect(stop).toContain("core = desktopGoCore(), savedChat = saved.get(),");
    expect(
      stop.match(
        /await savedChat\.close\(\); if \(saved\.get\(\) === savedChat\) saved\.set\(null\);/g,
      ),
    ).toHaveLength(1);
    // Quit keeps its own compare-and-clear in the collection step, on the cell
    // main lends by reference.
    const collect = (await readFile(collectSource, "utf8")).replace(
      /\s+/g,
      " ",
    );
    expect(
      collect.match(
        /await savedChat\.close\(\); if \(ports\.savedBridge\.get\(\) === savedChat\) ports\.savedBridge\.set\(null\);/g,
      ),
    ).toHaveLength(1);
    expect(composition("quit")).toContain("savedBridge: done.bridge.saved,");
  });

  it("reads the bridge once at Quit and clears the relay as it is collected", async () => {
    const collect = (await readFile(collectSource, "utf8")).replace(
      /\s+/g,
      " ",
    );
    expect(collect).toContain(
      "const core = ports.desktopGoCore(); const savedChat = ports.savedBridge.get(); const quitStartDeadlineAt =",
    );
    expect(collect).toContain(
      '} else if (savedChat) { ports.savedBridge.set(null); beforeCore = { name: "saved-chat-bridge", close: () => savedChat.close(), }; }',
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
    // Quit closes the relay after Route B, as before.
    expect(collect.indexOf('name: "route-b"')).toBeLessThan(
      collect.indexOf("const relay = ports.takeRelay();"),
    );
  });

  it("lends the bridge to the configuration drain as a getter on its cell", async () => {
    expect(composition("configuration")).toContain(
      "savedChatBridgeRuntime: () => done.bridge.saved.get(),\n",
    );
    expect(await readFile(configurationAssemblySource, "utf8")).toContain(
      "savedChatBridgeRuntime: ports.savedChatBridgeRuntime,",
    );
  });
});
