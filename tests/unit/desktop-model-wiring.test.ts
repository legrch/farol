import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, entry, everyStep, lends } from "../support/composition";

// The model route readers and the Codex host path helpers live in
// apps/desktop/runtime/model.ts, bound to the build's constants in
// apps/desktop/model/assembly.ts; both are tested there. Nothing else checks
// which main-process state each port reads, that the names main keeps still
// reach the one owner, or that every factory still receives them by their old
// names, so a swapped getter or a port left on a stale copy would pass every
// other test. This asserts the wiring as text; it executes nothing from the composition.

const connectorAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/connector/assembly.ts",
);
const endpointSource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/runtime/endpoint.ts",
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

describe("model route host wiring in main", () => {
  it("publishes the model endpoint to its owner before its start is awaited", async () => {
    const endpoint = await readFile(endpointSource, "utf8");
    const published = endpoint.indexOf("\n  ports.publish(lifecycle);");
    const started = endpoint.indexOf(
      "\n  if (lifecycle) await startModelEndpoint(lifecycle);",
    );
    expect(published).toBeGreaterThan(0);
    expect(started).toBeGreaterThan(published);
    expect(composition("owners")).toContain(
      "publish: cells.desk.modelLifecycle.set,",
    );
  });

  it("lends each cell as a late getter", async () => {
    const { block } = await read();
    for (const name of ["window", "configuration", "modelLifecycle"] as const)
      expect(block).toContain(lends(name));
  });

  it("shares each const owner, helper and pure function by reference, assigning nothing back", async () => {
    const { block } = await read();
    for (const name of [
      "app",
      "dialog",
      "os",
      "statePaths",
      "buildIdentity",
      "buildEnvironment",
      "activeDesktopIdentity",
    ])
      expect(block).toContain(` ${name},`);
    expect(block).toContain(" env: process.env,");
    expect(block).not.toMatch(/\(value\) =>/);
    expect(block).not.toMatch(/ set[A-Z]\w*:/);
    // The constants and pure readers are bound once, in the assembly.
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
      "createModelHost({ ...ports, FAROL_MODEL_ENABLED, FAROL_PROVIDER_ID, ROUTE_B_MODEL, desktopCodexConfigPath, desktopCodexChildHomes, detectCodexHostPresence, });",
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
      "resp_e2e",
      "msg_e2e",
      "S35-TA-2",
      "bearer-token",
      "detectCodexHostPresence({",
      "CODEX_HOST_RUNTIME_UNSAFE",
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
      "farolModelProviderSpec",
      "farolModelCodexHostPresence",
    ])
      expect(configuration).toContain(`${name}: done.modelHost.${name},`);
    expect(composition("owners")).toContain(
      "syntheticTurn: done.modelHost.syntheticModelTurnHandler,",
    );
    for (const name of [
      "selectedSupportExportTarget",
      "farolModelCodexConfigPath",
      "syntheticModelTurnHandler",
      "farolModelProviderSpec",
      "farolModelCodexHostPresence",
    ])
      expect(everyStep()).not.toContain(`function ${name}(`);
    // The three host paths also serve the connector and product-agent code.
    const source = composition("status");
    const wrapper = (header: string, call: string) => {
      const begin = source.indexOf(header);
      expect(begin, header).toBeGreaterThanOrEqual(0);
      expect(source.slice(begin, source.indexOf("\n}\n", begin) + 3)).toBe(
        `${header}\n  return modelHost.${call};\n}\n`,
      );
    };
    wrapper(
      "async function codexHostRuntimeRoot(): Promise<string> {",
      "codexHostRuntimeRoot()",
    );
    wrapper(
      "async function codexHostHomeOption(): Promise<\n  Readonly<{ codexHomePath?: string }>\n> {",
      "codexHostHomeOption()",
    );
    wrapper(
      "async function codexHostProcessHomePath(): Promise<string> {",
      "codexHostProcessHomePath()",
    );
  });

  it("keeps the Computer MCP lifecycle and its stop with the connector host", async () => {
    const connector = await readFile(connectorAssemblySource, "utf8");
    expect(connector).toContain("function computerMcpLifecycle(): L {");
    expect(connector).toContain("async function stopAndConfirmComputerMcp(");
    // Main still builds the concrete lifecycle.
    expect(entry()).toContain("new PrivateMcpLifecycle(");
    expect(composition("services")).toContain(
      "createLifecycle: parts.createComputerLifecycle,",
    );
  });

  it("still passes the wrappers to each factory by their old names", async () => {
    // The two product-agent / connector-host ports, the configuration model and
    // support factories, and the model start.
    const host = composition("host");
    const tasks = composition("tasks");
    const configuration = composition("configuration");
    for (const name of [
      "codexHostRuntimeRoot",
      "codexHostProcessHomePath",
      "codexHostHomeOption",
    ]) {
      expect(host).toContain(`${name}: () => status.${name}(),`);
      expect(tasks).toContain(`${name}: later.${name},`);
      expect(configuration).toContain(`${name}: done.${name},`);
    }
    const assembly = (
      await readFile(configurationAssemblySource, "utf8")
    ).replace(/\s+/g, " ");
    expect(assembly).toContain(
      " farolModelProviderSpec: ports.farolModelProviderSpec, farolModelCodexConfigPath: ports.farolModelCodexConfigPath, farolModelCodexHostPresence: ports.farolModelCodexHostPresence, previewFarolModelConfigBlock,",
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

  it("keeps the synthetic reply behind the E2E double gate", async () => {
    const endpoint = (await readFile(endpointSource, "utf8")).replace(
      /\s+/g,
      " ",
    );
    expect(endpoint).toContain(
      'const modelSyntheticReply = ports.env.FAROL_E2E === "1" ? ports.env.FAROL_MODEL_E2E_SYNTHETIC_REPLY : undefined;',
    );
    expect(endpoint).toContain("syntheticReply: modelSyntheticReply,");
    const flat = composition("owners").replace(/\s+/g, " ");
    expect(flat).toContain(
      "env: process.env, stateRoot: statePaths().modelEndpoint,",
    );
    expect(flat).toContain(
      "syntheticTurn: done.modelHost.syntheticModelTurnHandler,",
    );
    expect(flat).not.toContain("syntheticModelTurnHandler(");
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
