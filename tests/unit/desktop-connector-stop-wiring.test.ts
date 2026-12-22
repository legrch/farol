import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, entry, everyStep, lends } from "../support/composition";

// The connector stop lives in apps/desktop/connector/stop.ts and is tested
// there with injected ports. Nothing else checks which main-process state each
// port reads, that the wrappers main keeps still reach the one owner, or that
// the stop is still lent by its old name to every consumer, so a swapped getter
// or a port left on a stale copy would pass every other test. This asserts the
// wiring as text; it executes nothing from the composition.

const connectorAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/connector/assembly.ts",
);
const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);

async function read(): Promise<{ source: string; flat: string; body: string }> {
  const source = await readFile(connectorAssemblySource, "utf8");
  const begin = source.indexOf("function connectorStop() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = source
    .slice(begin, source.indexOf("\n  }\n", begin) + 4)
    .replace(/\s+/g, " ");
  return { source, flat: source.replace(/\s+/g, " "), body };
}

async function lentTo(assembly: string): Promise<string> {
  const source = composition("services");
  const begin = source.indexOf(` = ${assembly}({`);
  expect(begin).toBeGreaterThanOrEqual(0);
  return source
    .slice(begin, source.indexOf("\n});\n", begin) + 1)
    .replace(/\s+/g, " ");
}

const stateSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/host/state.ts",
);

describe("connector stop wiring in main", () => {
  it("lends each cell as a late getter", async () => {
    const { body } = await read();
    const lent = await lentTo("assembleConnector");
    expect(body).toContain("secureMcpConnectorRuntime: state.runtime.get,");
    expect(body).toContain("desktopGoCore: ports.desktopGoCore,");
    expect(lent).toContain(" state: cells.connector,");
    expect(await readFile(stateSource, "utf8")).toContain(
      "connector: connectorCells(),",
    );
    expect(lent).toContain(lends("desktopGoCore"));
  });

  it("shares the bridge's saved-chat cell by reference, not a copy of its value", async () => {
    const { body } = await read();
    expect(body).toContain(" saved: ports.savedChatBridge(),");
    const lent = await lentTo("assembleConnector");
    expect(lent).toContain(" savedChatBridge: () => bridge.saved,");
    expect(lent).not.toContain("bridge.saved.get()");
  });

  it("lends the function ports and builds the concrete lifecycle in main", async () => {
    const { body } = await read();
    expect(body).toContain(" operationsStore, statePaths,");
    expect(body).toContain("createLifecycle: ports.createLifecycle,");
    expect(await lentTo("assembleConnector")).toContain(
      "createLifecycle: parts.createComputerLifecycle,",
    );
    expect(entry().replace(/\s+/g, " ")).toContain(
      "createComputerLifecycle: (secureMcpLaunch) => new PrivateMcpLifecycle(secureMcpLaunch),",
    );
  });

  it("builds the stop lazily and caches it", async () => {
    const { source, body } = await read();
    expect(body).toContain("(connectorStopCache ??= createConnectorStop({");
    expect(source).toContain("let connectorStopCache");
  });

  it("keeps thin wrappers that delegate with every argument and no default of their own", async () => {
    const { flat } = await read();
    expect(flat).toContain(
      "function computerMcpLifecycle(): L { return connectorStop().computerMcpLifecycle(); }",
    );
    expect(flat).toContain(
      'async function stopAndConfirmComputerMcp( ...args: Parameters< ReturnType<typeof connectorStop>["stopAndConfirmComputerMcp"] > ): Promise<void> { return connectorStop().stopAndConfirmComputerMcp(...args); }',
    );
  });

  it("no longer owns the lifecycle singleton or drains the connector itself", async () => {
    const source = (await read()).source + entry() + everyStep();
    expect(source).not.toContain("desktopComputerMcpLifecycle");
    expect(source).not.toContain("drainComputerConnector");
  });

  it("still lends the wrappers to every consumer by their old names", async () => {
    // The installed-update host takes the stop as its connector stopper.
    expect(composition("services")).toContain(
      "stopConnector: connectorHost.stopAndConfirmComputerMcp,\n",
    );
    expect(composition("owners")).toContain(
      "done.connectorHost.computerMcpLifecycle",
    );
    expect(composition("quit")).toContain(
      "stopAndConfirmComputerMcp: connectorHost.stopAndConfirmComputerMcp,",
    );
    // The supervisor and the connector start take both, and so does the
    // configuration drain.
    const { flat } = await read();
    expect(flat).toContain(" computerMcpLifecycle, stopAndConfirmComputerMcp,");
    expect(flat).toContain(" stopAndConfirmComputerMcp, computerMcpLifecycle,");
    const configuration = (
      await readFile(configurationAssemblySource, "utf8")
    ).replace(/\s+/g, " ");
    expect(configuration).toContain(
      "const { computerMcpLifecycle, stopAndConfirmComputerMcp } = connector;",
    );
    expect(configuration).toContain(
      " computerMcpLifecycle, stopAndConfirmComputerMcp, savedChatBridgeRuntime:",
    );
  });
});
