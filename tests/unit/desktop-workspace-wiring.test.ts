import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";

// The workspace host lives in apps/desktop/configuration/workspace.ts and is
// composed by apps/desktop/shell/workspace.ts, each tested there with injected
// ports. Nothing else checks which main-process state each port reads or that
// every consumer still gets the functions by their old names, so a swapped
// getter or a port left on a stale copy would pass every other test. This
// asserts the wiring as text; it executes nothing from main.ts.

const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);
const mainSource = path.resolve(
  import.meta.dirname,
  "../../src/apps/desktop/main.ts",
);

async function read(): Promise<{ source: string; flat: string; body: string }> {
  const source = await readFile(mainSource, "utf8");
  const begin = source.indexOf("} = createShellWorkspace({");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = source
    .slice(begin, source.indexOf("\n});\n", begin) + 4)
    .replace(/\s+/g, " ");
  return { source, flat: source.replace(/\s+/g, " "), body };
}

describe("workspace host wiring in main", () => {
  it("lends each main let as a late getter and keeps every let declared", async () => {
    const { source, body } = await read();
    expect(body).toContain(
      "secureMcpConnectorRuntime: () => connectorState.runtime.get(),",
    );
    expect(source).toContain("\nconst connectorState = connectorCells();\n");
    for (const name of ["configuration", "window"]) {
      expect(body).toContain(`${name}: () => ${name},`);
      // A lent variable stays a `let` main owns, not a copy taken at creation.
      expect(source).toMatch(new RegExp(`\\nlet ${name}\\b`));
    }
  });

  it("shares the const owners and the function ports by reference", async () => {
    const { source, body } = await read();
    // Declared after the composition, so read on first use.
    expect(body).toContain(
      " authorityTransitions: () => authorityTransitions, desktopAdmission: () => desktopAdmission, codexAgentOperationActive,",
    );
    expect(body).toContain(" workspaceCheckEvidence,");
    expect(body).toContain(" discoverExecutables,");
    expect(source).toMatch(/\nconst authorityTransitions\b/);
    expect(source).toMatch(/\nconst desktopAdmission\b/);
  });

  it("lends main's own dialog module and the live environment", async () => {
    const { source, body } = await read();
    expect(body).toContain(" dialog, ");
    expect(source).toMatch(/\n  dialog,\n[^;]*\n\} from "electron";/);
    // The live environment object, so a seam set after start is still seen.
    expect(body).toContain("env: process.env,");
  });

  it("no longer owns the selection, the drift scan or the confirmation dialog", async () => {
    const { source } = await read();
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
    const { flat } = await read();
    expect(flat).toContain(
      "const { measuredRootIdentity, withdrawDriftedWorkspaceChecksAtLaunch, selectedWorkspace, reverifyDiscoveredCandidate,",
    );
  });

  it("still lends the wrappers to every consumer by their old names", async () => {
    const { flat } = await read();
    // The Computer step takes the selection and the measurement.
    expect(flat).toContain(" selectedWorkspace, measuredRootIdentity,");
    // The Codex and tunnel-client verification takes the reverification.
    const configuration = (
      await readFile(configurationAssemblySource, "utf8")
    ).replace(/\s+/g, " ");
    expect(flat).toContain(" reverifyDiscoveredCandidate,");
    expect(configuration).toContain(
      " reverifyDiscoveredCandidate: ports.reverifyDiscoveredCandidate, discoverExecutables,",
    );
    for (const name of ["selectedWorkspace", "measuredRootIdentity"])
      expect(configuration).toContain(` ${name}: ports.${name},`);
    // The launch scan is awaited once before the app resumes.
    expect(flat).toContain(
      "const driftSettled = await withdrawDriftedWorkspaceChecksAtLaunch();",
    );
  });

  it("lets Quit look at the operations log without opening one", async () => {
    const { flat } = await read();
    expect(flat).toContain("operationsLog: openedOperationsStore,");
  });

  it("keeps the pending pick in main, beside the wrappers' consumer", async () => {
    const { source } = await read();
    expect(source).toMatch(/\nlet pendingWorkspacePick\b/);
  });
});
