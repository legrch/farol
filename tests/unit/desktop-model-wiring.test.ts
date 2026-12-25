import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep, lends } from "../support/composition";

// The Codex host path helpers live in apps/desktop/runtime/model.ts, bound to the
// path functions in apps/desktop/model/assembly.ts; both are tested there.
// Nothing else checks which main-process state each port reads, that the names
// main keeps still reach the one owner, or that every factory still receives
// them by their old names, so a swapped getter or a port left on a stale copy
// would pass every other test. This asserts the wiring as text; it executes
// nothing from the composition.

const connectorAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/connector/assembly.ts",
);
const configurationAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/configuration/assembly.ts",
);

async function read(): Promise<{
  source: string;
  block: string;
  flat: string;
}> {
  const source = composition("status");
  const begin = source.indexOf("\nconst modelHost = assembleModelHost({");
  expect(begin).toBeGreaterThanOrEqual(0);
  const block = source
    .slice(begin, source.indexOf("\n});\n", begin) + 4)
    .replace(/\s+/g, " ");
  return { source, block, flat: source.replace(/\s+/g, " ") };
}

describe("Codex host path wiring in main", () => {
  it("lends the window as a late getter", async () => {
    const { block } = await read();
    expect(block).toContain(lends("window"));
  });

  it("shares each const owner, helper and pure function by reference, assigning nothing back", async () => {
    const { block } = await read();
    for (const name of [
      "app",
      "dialog",
      "os",
      "buildIdentity",
      "buildEnvironment",
      "activeDesktopIdentity",
    ])
      expect(block).toContain(` ${name},`);
    expect(block).toContain(" env: process.env,");
    expect(block).not.toMatch(/\(value\) =>/);
    expect(block).not.toMatch(/ set[A-Z]\w*:/);
    // The pure readers are bound once, in the assembly.
    const assembly = (
      await readFile(
        path.resolve(
          import.meta.dirname,
          "../../apps/desktop/model/assembly.ts",
        ),
        "utf8",
      )
    ).replace(/\s+/g, " ");
    expect(assembly).toContain(
      "createModelHost({ ...ports, desktopCodexConfigPath, desktopCodexChildHomes, });",
    );
  });

  it("keeps none of the moved bodies in the composition", () => {
    const source = everyStep();
    const flat = source.replace(/\s+/g, " ");
    expect(source).not.toContain("codexHostHomePath");
    for (const fragment of [
      "SUPPORT_EXPORT_E2E_TARGET_INVALID",
      "Farol-Support-",
      "showSaveDialog",
      "FAROL_MODEL_E2E_CODEX_CONFIG_PATH",
      "CODEX_HOST_HOME_UNSAFE",
      "CODEX_HOST_PROCESS_HOME_UNSAFE",
      "desktopCodexChildHomes(buildEnvironment",
    ])
      expect(flat).not.toContain(fragment);
    expect(source).not.toContain("createModelHost(");
    expect(source.match(/assembleModelHost\(/g)).toHaveLength(1);
  });

  it("keeps the old names, each reaching the one owner", () => {
    const configuration = composition("configuration");
    for (const name of [
      "selectedSupportExportTarget",
      "farolModelCodexConfigPath",
    ]) {
      expect(configuration).toContain(`${name}: done.modelHost.${name},`);
      expect(everyStep()).not.toContain(`function ${name}(`);
    }
    // The host's home also serves the connector code.
    const source = composition("status");
    const wrapper = (header: string, call: string) => {
      const begin = source.indexOf(header);
      expect(begin, header).toBeGreaterThanOrEqual(0);
      expect(source.slice(begin, source.indexOf("\n}\n", begin) + 3)).toBe(
        `${header}\n  return modelHost.${call};\n}\n`,
      );
    };
    wrapper(
      "async function codexHostProcessHomePath(): Promise<string> {",
      "codexHostProcessHomePath()",
    );
  });

  it("keeps the Computer MCP lifetime with the connector host", async () => {
    const connector = await readFile(connectorAssemblySource, "utf8");
    // The core owns the launch root: the desktop holds only its bridge.
    expect(connector).toContain("new ComputerLifetime(");
    expect(everyStep()).not.toContain("new ComputerLifetime(");
  });

  it("still passes them to each factory by their old names", async () => {
    // The configuration's model and support factories, and the connector.
    const configuration = composition("configuration");
    const assembly = (
      await readFile(configurationAssemblySource, "utf8")
    ).replace(/\s+/g, " ");
    expect(assembly).toContain(
      " farolModelCodexConfigPath: ports.farolModelCodexConfigPath, rollbackFarolModelConfigBlock, rollbackFarolModelProviderSelection,",
    );
    expect(configuration).toContain(
      "openExternal: (url) => shell.openExternal(url),",
    );
    expect(assembly).toContain(
      " configurationFailure, openExternal: ports.openExternal, selectedSupportExportTarget: ports.selectedSupportExportTarget,",
    );
    // A Quit during the wait for the home path builds no connector runtime.
    expect(composition("owners").replace(/\s+/g, " ")).toContain(
      "const homePath = await done.codexHostProcessHomePath(); proceed(); const connectorRuntime = new SecureMcpConnectorRuntime( { root: statePaths().secureMcpConnector, homePath,",
    );
  });

  it("creates the owner after the values it copies and before any startup step", () => {
    const status = composition("status");
    const created = status.indexOf("\nconst modelHost = assembleModelHost({");
    // The boot identity provides buildEnvironment and activeDesktopIdentity.
    const identity = status.indexOf("\n} = base.environment;");
    expect(identity).toBeGreaterThanOrEqual(0);
    expect(created).toBeGreaterThan(identity);
    const host = composition("host");
    const composed = host.indexOf("composeStatus(base, earlier, {");
    expect(composed).toBeGreaterThan(host.indexOf("createBase(inputs)"));
    expect(composed).toBeLessThan(host.indexOf("startDesktop("));
  });
});
