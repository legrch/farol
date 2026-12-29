import { readFile } from "node:fs/promises";
import path from "node:path";
import { expect, it, vi } from "vitest";
import {
  createExecutableHost,
  type ExecutableHostPorts,
} from "../../apps/desktop/host/computer/executable";
import { TUNNEL_CLIENT } from "../../apps/desktop/connector/client";

// Executes the actual composition functions with controlled ports. This is
// selection/refusal evidence, not native execution or upstream qualification.
// The composition lives in apps/desktop/host/computer/executable.ts; the wiring that
// reaches it from main is pinned in desktop-executable-wiring.test.ts.
function harness(fixture?: string) {
  const directory = "/qualified/app/resources";
  const probe = {
    executablePath: path.join(directory, TUNNEL_CLIENT.entry),
    executableSha256: TUNNEL_CLIENT.sha256,
    version: TUNNEL_CLIENT.version,
    protocol: "openai-tunnel-client/v1",
  };
  const probeTunnelClient = vi.fn(async (..._input: unknown[]) => probe);
  const recordSecureMcpTunnelClient = vi.fn(async () => ({
    ok: true,
    snapshot: { status: "error", error: "SETTINGS_READ_FAILED" },
  }));
  const ports = {
    directory,
    env:
      fixture === undefined
        ? {}
        : { FAROL_E2E: "1", FAROL_E2E_TUNNEL_CLIENT: fixture },
    configuration: () => ({ recordSecureMcpTunnelClient }),
    probeTunnelClient,
    configurationFailure: (code: string) => ({ ok: false, code }),
  };
  const host = createExecutableHost(ports as unknown as ExecutableHostPorts);
  const verify = host.verifyTunnelClientExecutable;
  return {
    verify,
    probeTunnelClient,
    recordSecureMcpTunnelClient,
    directory,
  };
}
it("refuses an external selection before probing or recording it", async () => {
  const h = harness();
  expect(await h.verify("/opt/homebrew/bin/tunnel-client")).toEqual({
    ok: false,
    code: "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
  });
  expect(h.probeTunnelClient).not.toHaveBeenCalled();
  expect(h.recordSecureMcpTunnelClient).not.toHaveBeenCalled();
});
it("pins app-owned bytes independently of a supplied discovery expectation", async () => {
  const h = harness();
  const selected = path.join(h.directory, TUNNEL_CLIENT.entry);
  await h.verify(selected, {
    canonicalPath: "/arbitrary",
    sha256: "f".repeat(64),
  });
  expect(h.probeTunnelClient).toHaveBeenCalledWith({
    executablePath: selected,
    expectedDiscovery: {
      canonicalPath: selected,
      sha256: TUNNEL_CLIENT.sha256,
    },
  });
  expect(h.recordSecureMcpTunnelClient).toHaveBeenCalledTimes(1);
});
it("verifies the guarded exact E2E fixture without accepting another path", async () => {
  const fixture = "/test-owned/tunnel-client";
  const h = harness(fixture);
  await h.verify(fixture);
  expect(h.probeTunnelClient).toHaveBeenCalledWith({ executablePath: fixture });
  h.probeTunnelClient.mockClear();
  await h.verify("/another/tunnel-client");
  expect(h.probeTunnelClient).not.toHaveBeenCalled();
});
it("records nothing where Go refuses to replace an active connector's client", async () => {
  const h = harness();
  h.probeTunnelClient.mockRejectedValue(new Error("CONNECTOR_STOP_REQUIRED"));
  const selected = path.join(h.directory, TUNNEL_CLIENT.entry);
  expect(await h.verify(selected)).toEqual({
    ok: false,
    code: "CONNECTOR_STOP_REQUIRED",
  });
  expect(h.recordSecureMcpTunnelClient).not.toHaveBeenCalled();
});
it("keeps the bundled pin on the reviewed build of the dependency registry", async () => {
  const registry = JSON.parse(
    await readFile(
      path.resolve(
        import.meta.dirname,
        "../../tooling/external-dependencies.json",
      ),
      "utf8",
    ),
  ) as {
    dependencies: {
      tunnelClient: {
        builds: Record<string, { sha256: string; bytes: number }>;
      };
    };
  };
  expect(registry.dependencies.tunnelClient.builds.arm64).toEqual({
    sha256: TUNNEL_CLIENT.sha256,
    bytes: TUNNEL_CLIENT.size,
  });
});
