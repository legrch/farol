import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep, lends } from "../support/composition";

// The workspace host lives in apps/desktop/configuration/workspace.ts and is
// composed by apps/desktop/shell/workspace.ts, each tested there with injected
// ports. Nothing else checks which main-process state each port reads or that
// every consumer still gets the functions by their old names, so a swapped
// getter or a port left on a stale copy would pass every other test. This
// asserts the wiring as text; it executes nothing from the composition.

const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);

async function read(): Promise<{ source: string; flat: string; body: string }> {
  const source = composition("tasks");
  const begin = source.indexOf("const workspaces = createShellWorkspace({");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = source
    .slice(begin, source.indexOf("\n});\n", begin) + 4)
    .replace(/\s+/g, " ");
  return { source, flat: source.replace(/\s+/g, " "), body };
}

const stateSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/host/state.ts",
);

describe("workspace host wiring in main", () => {
  it("lends each cell as a late getter", async () => {
    const { body } = await read();
    expect(body).toContain(
      "secureMcpConnectorRuntime: () => cells.connector.runtime.get(),",
    );
    expect(await readFile(stateSource, "utf8")).toContain(
      "connector: connectorCells(),",
    );
    for (const name of ["configuration", "window"] as const)
      expect(body).toContain(lends(name).trim());
  });

  it("shares the const owners and the function ports by reference", async () => {
    const { body } = await read();
    // Built after the composition, so read on first use.
    expect(body).toContain(
      " authorityTransitions: () => cells.authority.transitions, desktopAdmission: later.desktopAdmission, codexAgentOperationActive: tasks.codexAgentOperationActive,",
    );
    expect(body).toContain(" workspaceCheckEvidence,");
    expect(body).toContain(" discoverExecutables,");
    expect(composition("host")).toContain(
      "desktopAdmission: () => services.desktopAdmission,",
    );
  });

  it("lends main's own dialog module and the live environment", async () => {
    const { source, body } = await read();
    expect(body).toContain(" dialog, ");
    expect(source).toContain('import { app, dialog } from "electron";');
    // The live environment object, so a seam set after start is still seen.
    expect(body).toContain("env: process.env,");
  });

  it("no longer owns the selection, the drift scan or the confirmation dialog", async () => {
    const source = everyStep();
    for (const moved of [
      "FAROL_WORKSPACE_ROOT_DRIFT",
      "FAROL_WORKSPACE_ROOT_OBSERVED",
      "FAROL_E2E_CANCEL_WORKSPACE_PICKER",
      "Choose a workspace",
      "classifyWorkspaceRootDrift",
      "UNTRUSTED_CANDIDATE_DIALOG",
      "reverifyDiscoveredCandidateImpl",
      "lstat(root, { bigint: true })",
      "createWorkspaceHost(",
    ])
      expect(source).not.toContain(moved);
  });

  it("takes the four folder functions from the composition under their old names", async () => {
    const { source } = await read();
    expect(source).toContain("...workspaces,");
    expect(composition("startup")).toContain(
      "await done.withdrawDriftedWorkspaceChecksAtLaunch()",
    );
  });

  it("still lends the wrappers to every consumer by their old names", async () => {
    // The Computer step takes the selection and the measurement; the Codex and
    // tunnel-client verification takes the reverification.
    const lent = composition("configuration").replace(/\s+/g, " ");
    const configuration = (
      await readFile(configurationAssemblySource, "utf8")
    ).replace(/\s+/g, " ");
    for (const name of [
      "selectedWorkspace",
      "measuredRootIdentity",
      "reverifyDiscoveredCandidate",
    ])
      expect(lent).toContain(` ${name}: done.${name},`);
    expect(configuration).toContain(
      " reverifyDiscoveredCandidate: ports.reverifyDiscoveredCandidate, discoverExecutables,",
    );
    for (const name of ["selectedWorkspace", "measuredRootIdentity"])
      expect(configuration).toContain(` ${name}: ports.${name},`);
    // The launch scan is awaited once before the app resumes.
    expect(composition("startup")).toContain(
      "const driftSettled = await done.withdrawDriftedWorkspaceChecksAtLaunch();",
    );
    expect(
      everyStep().match(/withdrawDriftedWorkspaceChecksAtLaunch\(/g),
    ).toHaveLength(1);
  });

  it("lets Quit look at the operations log without opening one", () => {
    expect(composition("quit")).toContain(
      "operationsLog: done.openedOperationsStore,",
    );
  });

  it("keeps the pending pick in its cell, beside the edit", async () => {
    expect(await readFile(stateSource, "utf8")).toContain(
      "pick: createCell<PendingWorkspacePickValue | null>(null),",
    );
  });
});
