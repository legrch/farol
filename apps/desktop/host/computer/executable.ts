import path from "node:path";
import type { BrowserWindow, OpenDialogOptions } from "electron";
import type { ProductConfigurationService } from "../../settings/product";
import type { SecureMcpConnectorRuntime } from "../../computer/connector/remote";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../../ipc/configuration/contract";
import { TUNNEL_CLIENT } from "../../computer/connector/command/client";

// Which Codex and which tunnel client the owner names: the guarded E2E overrides
// and the owner's file choice. Go checks a Codex that is named here and saves it;
// the tunnel client is probed and recorded below. Main keeps every owner; each
// `let` there is a late getter here, so a value is read at the moment it is
// needed, never at the moment this is built. An E2E override counts only while
// FAROL_E2E is exactly "1", and only as an absolute path with no NUL byte. The
// tunnel client is the one bundled with the app unless an E2E fixture names
// another; any other path is refused before it is probed. Every refusal keeps
// its code, and the probes remain the sole authority on whether a binary runs.

export type ExecutableHostPorts = Readonly<{
  configuration: () => Pick<
    ProductConfigurationService,
    "recordSecureMcpTunnelClient"
  > | null;
  window: () => BrowserWindow | null;
  showOpenDialog: (
    window: BrowserWindow,
    options: OpenDialogOptions,
  ) => Promise<Readonly<{ canceled: boolean; filePaths: string[] }>>;
  directory: string;
  configurationFailure: (
    error: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  probeTunnelClient: SecureMcpConnectorRuntime["probe"];
  env: Readonly<Record<string, string | undefined>>;
}>;

// What Go refuses a tunnel client with, in the words of the window. It judges the
// choice around its probe: over the saved settings and the client that runs.
const clientRefusals = [
  "SETTINGS_UNAVAILABLE",
  "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
  "CONNECTOR_STOP_REQUIRED",
  "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE",
  "TUNNEL_CLIENT_SELECTION_INVALID",
  "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
  "TUNNEL_CLIENT_INCOMPATIBLE",
] as const;

export function createExecutableHost(ports: ExecutableHostPorts) {
  const {
    configuration,
    window,
    showOpenDialog,
    directory,
    configurationFailure,
    probeTunnelClient,
    env,
  } = ports;

  function e2eCodexExecutable(): string | "invalid" | undefined {
    const testExecutable =
      env.FAROL_E2E === "1" ? env.FAROL_E2E_CODEX_EXECUTABLE : undefined;
    if (testExecutable === undefined) return undefined;
    return path.isAbsolute(testExecutable) && !testExecutable.includes("\0")
      ? testExecutable
      : "invalid";
  }

  async function selectedCodexExecutable(): Promise<
    string | "cancelled" | "invalid"
  > {
    const testExecutable = e2eCodexExecutable();
    if (testExecutable !== undefined) return testExecutable;
    const owner = window();
    if (!owner) return "invalid";
    const result = await showOpenDialog(owner, {
      title: "Choose the Codex executable",
      buttonLabel: "Verify Codex",
      properties: ["openFile"],
      securityScopedBookmarks: false,
    });
    if (result.canceled || result.filePaths.length !== 1) return "cancelled";
    const selected = result.filePaths[0];
    return selected && path.isAbsolute(selected) && !selected.includes("\0")
      ? selected
      : "invalid";
  }

  function e2eTunnelClientExecutable(): string | "invalid" | undefined {
    const testExecutable =
      env.FAROL_E2E === "1" ? env.FAROL_E2E_TUNNEL_CLIENT : undefined;
    if (testExecutable === undefined) return undefined;
    return path.isAbsolute(testExecutable) && !testExecutable.includes("\0")
      ? testExecutable
      : "invalid";
  }

  async function verifyTunnelClientExecutable(
    executablePath: string,
    expectedDiscovery?: Readonly<{ canonicalPath: string; sha256: string }>,
  ): Promise<ProductConfigurationResult> {
    const settings = configuration();
    if (!settings) return configurationFailure("SETTINGS_UNAVAILABLE");
    try {
      const fixture = e2eTunnelClientExecutable();
      const bundledPath = path.join(directory, TUNNEL_CLIENT.entry);
      const fixtureSelected =
        fixture !== undefined &&
        fixture !== "invalid" &&
        fixture === executablePath;
      if (!fixtureSelected && executablePath !== bundledPath)
        return configurationFailure("TUNNEL_CLIENT_EXECUTABLE_UNSAFE");
      const expected = fixtureSelected
        ? expectedDiscovery
        : { canonicalPath: bundledPath, sha256: TUNNEL_CLIENT.sha256 };
      const probe = await probeTunnelClient({
        executablePath,
        ...(expected ? { expectedDiscovery: expected } : {}),
      });
      const recorded = await settings.recordSecureMcpTunnelClient(probe);
      if (!recorded.ok) return ProductConfigurationResultSchema.parse(recorded);
      return ProductConfigurationResultSchema.parse({
        ...recorded,
        evidence: {
          kind: "connector.client-probe",
          version: probe.version,
          protocol: probe.protocol,
          executableSha256: probe.executableSha256,
        },
      });
    } catch (error) {
      const code = error instanceof Error ? error.message : "";
      const told = clientRefusals.find((known) => known === code);
      return configurationFailure(told ?? "TUNNEL_CLIENT_PROBE_FAILED");
    }
  }

  return {
    e2eCodexExecutable,
    selectedCodexExecutable,
    e2eTunnelClientExecutable,
    verifyTunnelClientExecutable,
  };
}
