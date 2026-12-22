import { readFile } from "node:fs/promises";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { composition, everyStep, lends } from "../support/composition";

// The executable host lives in apps/desktop/host/executable.ts and is tested
// there with injected ports. Nothing else checks which main-process state each
// port reads, that the wrappers main keeps still reach the one owner, or that
// every consumer still gets them by their old names, so a swapped getter or a
// port left on a stale copy would pass every other test. This asserts the
// wiring as text; it executes nothing from the composition.

const connectorAssemblySource = path.resolve(
  import.meta.dirname,
  "../../apps/desktop/connector/assembly.ts",
);

async function read(): Promise<{ source: string; flat: string; body: string }> {
  const source = composition("status");
  const begin = source.indexOf("function executableHost() {");
  expect(begin).toBeGreaterThanOrEqual(0);
  const body = source
    .slice(begin, source.indexOf("\n}\n", begin) + 2)
    .replace(/\s+/g, " ");
  return { source, flat: source.replace(/\s+/g, " "), body };
}

async function lentTo(step: string, assembly: string): Promise<string> {
  const source = composition(step);
  const begin = source.indexOf(` = ${assembly}({`);
  expect(begin).toBeGreaterThanOrEqual(0);
  return source
    .slice(begin, source.indexOf("\n});\n", begin) + 1)
    .replace(/\s+/g, " ");
}

describe("executable host wiring in main", () => {
  it("lends each cell as a late getter", async () => {
    const { body } = await read();
    expect(body).toContain(
      "secureMcpConnectorRuntime: cells.connector.runtime.get,",
    );
    expect(body).toContain(lends("configuration"));
    expect(body).toContain(lends("window"));
  });

  it("shares the const owners and the function ports by reference", async () => {
    const { source, body } = await read();
    expect(body).toContain(
      " statePaths, buildIdentity, directory, configurationFailure: base.configurationFailure, probeCodexHost, probeTunnelClient,",
    );
    expect(source).toMatch(/\nconst \{ cells, parts, directory \} = base;/);
    expect(source).toMatch(
      /\n {2}buildIdentity,\n[^}]*\bstatePaths,[^}]*\} = base\.environment;/,
    );
    expect(composition("base")).toContain(
      "...configurationFailures(cells.desk.configuration.get),",
    );
    expect(source).toContain(
      'import { probeCodexHost } from "../../../src/apps/desktop/codex-host-probe";',
    );
  });

  it("reaches the dialog and the environment at the call, through main's own modules", async () => {
    const { body } = await read();
    expect(body).toContain(
      "showOpenDialog: (owner, options) => dialog.showOpenDialog(owner, options),",
    );
    // The live environment object, so a seam set after start is still seen.
    expect(body).toContain("env: process.env,");
  });

  it("builds the host lazily and caches it", async () => {
    const { source, body } = await read();
    expect(body).toContain("(executableHostCache ??= createExecutableHost({");
    expect(source).toContain("let executableHostCache");
  });

  it("keeps thin wrappers that delegate to the one host under the old names", async () => {
    const { flat } = await read();
    expect(flat).toContain(
      'function e2eCodexExecutable(): string | "invalid" | undefined { return executableHost().e2eCodexExecutable(); }',
    );
    expect(flat).toContain(
      'function selectedCodexExecutable(): Promise< string | "cancelled" | "invalid" > { return executableHost().selectedCodexExecutable(); }',
    );
    expect(flat).toContain(
      "return executableHost().verifyCodexExecutable( executablePath, expectedDiscovery, ); }",
    );
    expect(flat).toContain(
      'function e2eTunnelClientExecutable(): string | "invalid" | undefined { return executableHost().e2eTunnelClientExecutable(); }',
    );
    expect(flat).toContain(
      "return executableHost().selectedTunnelClientExecutable(); }",
    );
    expect(flat).toContain(
      "return executableHost().verifyTunnelClientExecutable( executablePath, expectedDiscovery, ); }",
    );
  });

  it("no longer owns the E2E overrides, the picker or the probes' error mapping", async () => {
    const source = everyStep();
    for (const moved of [
      "FAROL_E2E_CODEX_EXECUTABLE",
      "FAROL_E2E_TUNNEL_CLIENT",
      "Choose the Codex executable",
      "Verify Codex",
      "CODEX_HOST_PROBE_FAILED",
      "CODEX_HOST_EXECUTABLE_UNSAFE",
      "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
      "TUNNEL_CLIENT_PROBE_FAILED",
      "recordCodexHostFailure",
      "recordSecureMcpTunnelClient",
      "TUNNEL_CLIENT.sha256",
    ])
      expect(source).not.toContain(moved);
  });

  it("still lends the wrappers to every consumer by their old names", async () => {
    // The connector start takes the fixture check and the verification.
    expect(await lentTo("services", "assembleConnector")).toContain(
      " e2eTunnelClientExecutable: later.e2eTunnelClientExecutable, verifyTunnelClientExecutable: later.verifyTunnelClientExecutable,",
    );
    const host = composition("host").replace(/\s+/g, " ");
    expect(host).toContain(
      "e2eTunnelClientExecutable: () => status.e2eTunnelClientExecutable(),",
    );
    expect(host).toContain(
      "verifyTunnelClientExecutable: (...args) => status.verifyTunnelClientExecutable(...args),",
    );
    expect(
      (await readFile(connectorAssemblySource, "utf8")).replace(/\s+/g, " "),
    ).toContain(
      " e2eTunnelClientExecutable: ports.e2eTunnelClientExecutable, verifyTunnelClientExecutable: ports.verifyTunnelClientExecutable, verifySelectedTunnelClient,",
    );
    // The tunnel-client and Codex steps take the selection, the fixture check
    // and the verification.
    const configuration = await lentTo(
      "configuration",
      "assembleConfiguration",
    );
    for (const name of [
      "selectedTunnelClientExecutable",
      "e2eTunnelClientExecutable",
      "verifyTunnelClientExecutable",
      "selectedCodexExecutable",
      "e2eCodexExecutable",
      "verifyCodexExecutable",
    ])
      expect(configuration).toContain(` ${name}: done.${name},`);
  });
});
