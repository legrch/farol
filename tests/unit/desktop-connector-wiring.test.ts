import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";

// The connector supervisor lives in apps/desktop/connector/supervisor.ts and
// is tested there with injected ports. Nothing else checks which main-process
// state each port reads, so a swapped getter would pass every other test. This
// asserts the wiring as text; it executes nothing from main.ts.

const connectorAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/connector/assembly.ts",
);
const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);
const mainSource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/main.ts",
);
const dispatchSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/dispatch.ts",
);

async function lentTo(assembly: string): Promise<string> {
  const source = await readFile(mainSource, "utf8");
  const begin = source.indexOf(` = ${assembly}({`);
  expect(begin).toBeGreaterThanOrEqual(0);
  return source
    .slice(begin, source.indexOf("\n});\n", begin) + 1)
    .replace(/\s+/g, " ");
}

describe("connector supervisor wiring in main", () => {
  it("lends each port its own main-process owner", async () => {
    const source = await readFile(connectorAssemblySource, "utf8");
    const begin = source.indexOf("const supervisor = connectorSupervisor({");
    expect(begin).toBeGreaterThanOrEqual(0);
    const body = source.slice(begin, source.indexOf("\n  });\n", begin) + 1);
    const flat = body.replace(/\s+/g, " ");
    const lent = await lentTo("assembleConnector");
    for (const name of [
      "configuration",
      "desktopGoCore",
      "window",
      "powerMonitor",
    ]) {
      expect(flat).toContain(` ${name}: ports.${name},`);
      expect(lent).toContain(` ${name}: () => ${name},`);
    }
    expect(flat).toContain(" secureMcpConnectorRuntime: state.runtime.get,");
    expect(flat).toContain(" connectorStartInFlight: state.startInFlight.get,");
    expect(flat).toContain(
      " authorityTransitions: () => authorityTransitions,",
    );
    expect(lent).toContain(" state: connectorState,");
    expect(lent).toContain(" authorityTransitions,");
    // The last fence recovery lives in the context owner, read through its cell.
    expect(flat).toContain(
      " summaryFenceRecovery: ports.summaryFenceRecovery,",
    );
    expect(lent).toContain(
      " summaryFenceRecovery: () => contextHost.recovery.get(),",
    );
    for (const [name, expression] of Object.entries({
      quitInProgress: "desktopAdmission.quitInProgress",
      installedUpdateAdmission: "desktopAdmission.installedUpdateAdmission",
      connectorTaskAdmission: 'desktopAdmission.occupied("connector-task")',
      connectorTaskAdmissionPurpose:
        "desktopAdmission.connectorTaskAdmissionPurpose",
      configurationRequests: "desktopAdmission.configurationRequests",
      workspaceMutationAdmission:
        'desktopAdmission.occupied("workspace-mutation")',
      reserveConnectorTask:
        'desktopAdmission.reserveAdmitted("connector-task")',
    }))
      expect(flat).toContain(`${name}: () => ${expression},`);
    expect(body).toContain("\n    buildId: buildIdentity.buildId,\n");
    for (const name of ["codexAgentOperationActive", "isolatedE2EHome"]) {
      expect(flat).toContain(` ${name}: ports.${name},`);
      expect(lent).toContain(` ${name},`);
    }
    for (const name of [
      "operationsStore",
      "computerMcpLifecycle",
      "stopAndConfirmComputerMcp",
      "reportConnectorTransport",
      "transitionRefusal",
      "configurationFailure",
    ])
      expect(body).toContain(`\n    ${name},\n`);
    // The start functions live in connector/start.ts and the assembly builds
    // them lazily; each port forwards to the same lazily built instance.
    expect(flat).toContain(
      "observeConnectorStart: (work) => connectorStart().observeConnectorStart(work),",
    );
    expect(flat).toContain(
      "startAdmittedSecureMcpConnector: (...args) => connectorStart().startAdmittedSecureMcpConnector(...args),",
    );
    expect(flat).toContain(
      "recordConnectorRuntime: (...args) => connectorStart().recordConnectorRuntime(...args),",
    );
  });

  it("lends the connector start each main-process owner, late for every let", async () => {
    const source = await readFile(connectorAssemblySource, "utf8");
    const begin = source.indexOf("function connectorStart() {");
    expect(begin).toBeGreaterThanOrEqual(0);
    const body = source
      .slice(begin, source.indexOf("\n  }\n", begin) + 4)
      .replace(/\s+/g, " ");
    const lent = await lentTo("assembleConnector");
    // Each owner main assigns is read afresh at every use through a getter.
    for (const name of ["configuration", "desktopGoCore"]) {
      expect(body).toContain(`${name}: ports.${name},`);
      expect(lent).toContain(` ${name}: () => ${name},`);
    }
    for (const [name, cell] of Object.entries({
      connectorCredentialStore: "credentialStore",
      secureMcpConnectorRuntime: "runtime",
      connectorStartCancellation: "startCancellation",
    }))
      expect(body).toContain(`${name}: state.${cell}.get,`);
    // The last fence recovery lives in the context owner, read through its cell.
    expect(body).toContain("summaryFenceRecovery: ports.summaryFenceRecovery,");
    expect(body).toContain(
      "setConnectorStartCancellation: state.startCancellation.set,",
    );
    expect(body).toContain(
      "setConnectorStartInFlight: state.startInFlight.set,",
    );
    // Each `const` owner is shared by reference, never copied.
    for (const name of [
      "desktopAdmission",
      "authorityTransitions",
      "buildIdentity",
    ]) {
      expect(body).toContain(` ${name},`);
      expect(lent).toContain(` ${name},`);
    }
    expect(body).toContain(" directory: ports.directory,");
    expect(lent).toContain(" directory,");
    // Declared after this assembly in main, so read when the start is built.
    expect(body).toContain(" installedUpdates: ports.installedUpdates(),");
    expect(lent).toContain(" installedUpdates: () => installedUpdates,");
    expect(body).toContain(
      " connectorAttemptGeneration: supervisor.connectorAttemptGeneration,",
    );
    // The assembly's own stop is lent directly: the start paths pass no
    // arguments, so its defaults still read the live owners at call time.
    expect(body).toContain(" stopAndConfirmComputerMcp,");
    expect(body).not.toContain("stopAndConfirmComputerMcp: (");
    expect(source).toContain("let connectorStartCache");
  });

  it("lends the connector check each main-process owner, late for every let", async () => {
    const source = await readFile(connectorAssemblySource, "utf8");
    const begin = source.indexOf("function connectorCheck() {");
    expect(begin).toBeGreaterThanOrEqual(0);
    const body = source
      .slice(begin, source.indexOf("\n  }\n", begin) + 4)
      .replace(/\s+/g, " ");
    const lent = await lentTo("assembleConnector");
    // Each `let` in main is a getter, read afresh at every use across each await.
    for (const name of [
      "configuration",
      "desktopGoCore",
      "chatGptRoute",
      "window",
      "selectedTaskId",
    ]) {
      expect(body).toContain(`${name}: ports.${name},`);
      expect(lent).toContain(` ${name}: () => ${name},`);
    }
    expect(body).toContain("secureMcpConnectorRuntime: state.runtime.get,");
    // Each `const` owner is shared by reference, never copied.
    for (const name of ["desktopAdmission", "buildIdentity"])
      expect(body).toContain(` ${name},`);
    expect(body).toContain(" liveTaskRoutes: ports.liveTaskRoutes(),");
    expect(lent).toContain(" liveTaskRoutes: () => liveTaskRoutes,");
    for (const name of ["connectorConnection", "currentConnectionStatus"])
      expect(body).toContain(` ${name}: supervisor.${name},`);
    expect(source).toContain("let connectorCheckCache");
    // Every caller reaches the check through the one lazily built instance.
    // The configuration dispatch holds the explicit check's call; the
    // configuration assembly lends it the accessor.
    expect(await readFile(dispatchSource, "utf8")).toContain(
      "connectorCheck().testConnectionCommand(",
    );
    const configuration = await readFile(configurationAssemblySource, "utf8");
    expect(configuration).toContain(
      "connector.check().checkSecureMcpAttachment(",
    );
    expect(configuration).toContain("connectorCheck: () => connector.check(),");
    expect((await readFile(mainSource, "utf8")) + source).not.toMatch(
      /\n *(?:async )?function (?:testConnectionCommand|checkSecureMcpAttachment)\(/,
    );
  });

  it("uses the supervisor's own state and functions, not a local copy", async () => {
    const source = await readFile(mainSource, "utf8");
    const end = source.indexOf("} = connectorHost;");
    const names = source
      .slice(source.lastIndexOf("const {", end), end)
      .match(/\w+/g)
      ?.slice(1);
    expect(names).toEqual([
      "connectionAdmissionInProgress",
      "connectorConnection",
      "captureConnectionStatus",
      "connectionStatusCurrent",
      "currentConnectionStatus",
      "connectorTransportWatch",
      "connectorTransportTimer",
      "connectorStatusTimer",
      "startConnectorTransportWatch",
    ]);
    for (const name of names ?? []) {
      expect(source).not.toMatch(
        new RegExp(`\\n(?:async )?function ${name}\\(`),
      );
      expect(source).not.toMatch(new RegExp(`\\n(?:let|const) ${name}\\b`));
    }
    // What only the other hosts call, they take from the same supervisor.
    const configuration = await readFile(configurationAssemblySource, "utf8");
    for (const name of [
      "captureConnectorStop",
      "ownerStoppedCurrent",
      "completedOwnerStop",
      "observedConnectorHealth",
    ])
      expect(configuration).toContain(`${name}: connector.${name},`);
    expect(await readFile(connectorAssemblySource, "utf8")).toContain(
      "...supervisor,",
    );
    // Quit's claim steps close the watch, both timers and the connection the
    // supervisor holds: main lends them to the Quit assembly, which hands them
    // to the claim factory, which owns the closing.
    const lent = source.slice(
      source.indexOf("\n  assembleQuit({"),
      source.indexOf("\n  });\n", source.indexOf("\n  assembleQuit({")),
    );
    const quitSource = await readFile(
      path.resolve(import.meta.dirname, "../../apps/desktop/host/quit.ts"),
      "utf8",
    );
    const claim = quitSource.slice(
      quitSource.indexOf("onClaim: quitClaim({"),
      quitSource.indexOf("preparationMs:"),
    );
    for (const name of [
      "connectorTransportWatch",
      "connectorTransportTimer",
      "connectorConnection",
      "connectorStatusTimer",
    ]) {
      expect(lent).toMatch(new RegExp(`\\n\\s+${name},\\n`));
      expect(claim).toMatch(new RegExp(`\\n\\s+${name}: ports\\.${name},\\n`));
    }
    const claimSource = await readFile(
      path.resolve(import.meta.dirname, "../../apps/desktop/host/claim.ts"),
      "utf8",
    );
    expect(claimSource).toContain(
      "ports.connectorTransportWatch.current?.close()",
    );
    expect(claimSource).toContain(
      "clearInterval(ports.connectorTransportTimer.current);",
    );
    expect(claimSource).toContain(
      "clearInterval(ports.connectorStatusTimer.current);",
    );
    expect(claimSource).toContain("ports.connectorConnection.close()");
  });
});

describe("connector owners lent to the launch resume and Quit", () => {
  const flat = async () =>
    (await readFile(mainSource, "utf8")).replace(/\s+/g, " ");

  it("lends Quit the live start, its cancellation and the launch check", async () => {
    const source = await flat();
    for (const port of [
      "cancelConnectorResume: () => { connectorState.startupResumeCancelled.set(true); },",
      "connectorStartCancellation: connectorState.startCancellation.get,",
      "secureMcpConnectorRuntime: connectorState.runtime.get,",
      "connectorStartInFlight: connectorState.startInFlight.get,",
      "startupConnectionChecking: connectorState.startupChecking.get,",
    ])
      expect(source).toContain(` ${port}`);
  });

  it("lets the launch resume see a cancel and end the connection check", async () => {
    const source = await flat();
    expect(source).toContain(
      "cancelled: connectorState.startupResumeCancelled.get,",
    );
    expect(source).toContain(
      "finishConnectionCheck: () => { connectorState.startupChecking.set(false); },",
    );
  });

  it("holds one authority reservation for the whole process", async () => {
    const source = await flat();
    // Main creates the one group and every owner outside it takes its member.
    expect(source.match(/authorityCells\(\)/g)).toHaveLength(1);
    expect(source).toContain(
      "const authority = authorityCells(); const authorityTransitions = authority.transitions;",
    );
    expect(source).not.toContain("new AuthorityTransitionReservation(");
  });
});
