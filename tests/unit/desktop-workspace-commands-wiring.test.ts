import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep, lends } from "../support/composition";

// The owner-workspace commands live in apps/desktop/configuration/files.ts and
// are composed by apps/desktop/shell/workspace.ts, each tested there with
// injected ports. Nothing else checks which main-process state each port reads
// or that every configuration factory still gets the commands by their old
// names, so a swapped getter or a port left on a stale copy would pass every
// other test. This asserts the wiring as text; it executes nothing from the composition.

const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);

function flat(text: string): string {
  return text.replace(/\s+/g, " ");
}

async function read(): Promise<{ source: string; flat: string; body: string }> {
  const source = composition("tasks");
  const begin = source.indexOf("const workspaces = createShellWorkspace({");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = flat(source.slice(begin, source.indexOf("\n});\n", begin) + 4));
  return { source, flat: flat(source), body };
}

const wrapped = [
  "verifiedProductWorkspace",
  "selectedWorkspaceFile",
  "workspaceReadFailure",
  "codexAgentCheckWorkspace",
  "inspectOwnerWorkspace",
  "listOwnerWorkspace",
  "workspaceCommandFailure",
  "workspaceMutationFailure",
  "goWorkspaceEditResult",
] as const;

describe("workspace commands wiring in main", () => {
  it("lends each cell as a late getter", async () => {
    const { body } = await read();
    for (const name of ["configuration", "desktopGoCore", "window"] as const)
      expect(body).toContain(lends(name).trim());
  });

  it("lends the compiled declaration as a getter and keeps it a const", async () => {
    const { body } = await read();
    expect(body).toContain(
      "compiledGoCore: () => base.declarations.compiledGoCore,",
    );
  });

  it("shares the const owners and the function port by reference", async () => {
    const { source, body } = await read();
    expect(body).toContain(
      " configurationFailure: base.configurationFailure, ",
    );
    expect(body).toContain(" nativeWorkspace, ");
    expect(source).toMatch(/\nconst nativeWorkspace\b/);
  });

  it("lends main's own dialog module and the live environment", async () => {
    const { body } = await read();
    expect(body).toContain(" dialog, ");
    // The live environment object, so a seam set after start is still seen.
    expect(body).toContain("env: process.env,");
  });

  it("takes each command from the composition under its old name", async () => {
    const { source } = await read();
    // The step hands the whole composition on; the configuration step takes
    // each by the same name.
    expect(source).toContain("...workspaces,");
    const configuration = composition("configuration");
    for (const name of wrapped)
      expect(configuration).toContain(`${name}: done.${name},`);
  });

  it("no longer owns the bodies it moved", async () => {
    const source = everyStep();
    for (const moved of [
      "FAROL_E2E_WORKSPACE_FILE",
      "securityScopedBookmarks",
      "go-settings-inspect",
      "root-recheck",
      "go-unavailable",
      "new GoSettingsListWorkspace",
      "WORKSPACE_COMMAND_APPROVAL_REQUIRED",
      "WORKSPACE_WRITE_APPROVAL_REQUIRED",
      "WORKSPACE_MUTATION_IN_PROGRESS",
      "WORKSPACE_SEARCH_TIMEOUT",
      "verifiedWorkspaceOf",
      "createWorkspaceCommands(",
      "new OperationsStore",
    ])
      expect(source).not.toContain(moved);
  });

  it("builds the verification authority in the task step and lends it on", async () => {
    const { source } = await read();
    expect(source).toContain(
      "const verificationWorkspaceAction =\n  createVerificationWorkspaceAction(nativeWorkspace);",
    );
    const authority = await readFile(
      path.resolve(
        import.meta.dirname,
        "../../src/apps/desktop/verification.ts",
      ),
      "utf8",
    );
    expect(authority).toMatch(
      /\n  return function verificationWorkspaceAction\(/,
    );
  });

  it("still lends the wrappers to every consumer by their old names", async () => {
    // The Computer step takes all of them: the composition lends each to the
    // configuration assembly, which hands it on under the same name.
    const configuration = (
      await readFile(configurationAssemblySource, "utf8")
    ).replace(/\s+/g, " ");
    const lent = flat(composition("configuration"));
    for (const name of [
      "selectedWorkspace",
      "measuredRootIdentity",
      "inspectOwnerWorkspace",
      "workspaceReadFailure",
      "verifiedProductWorkspace",
      "listOwnerWorkspace",
      "verificationWorkspaceAction",
      "selectedWorkspaceFile",
      "goWorkspaceEditResult",
      "workspaceMutationFailure",
      "workspaceCommandFailure",
      "codexAgentCheckWorkspace",
      "selectedChatGptAttachmentPaths",
    ]) {
      expect(lent).toContain(` ${name}: done.${name},`);
      expect(configuration).toContain(` ${name}: ports.${name},`);
    }
    expect(lent).toContain(
      " discoverWorkspaceGitMetadata: parts.discoverWorkspaceGitMetadata,",
    );
    expect(lent).toContain(
      " compiledGoCore: () => base.declarations.compiledGoCore,",
    );
    expect(lent).toContain(lends("desktopGoCore"));
    expect(configuration).toContain(
      " selectedWorkspace: ports.selectedWorkspace, measuredRootIdentity: ports.measuredRootIdentity, inspectOwnerWorkspace: ports.inspectOwnerWorkspace, buildIdentity, workspaceReadFailure: ports.workspaceReadFailure,",
    );
  });
});
