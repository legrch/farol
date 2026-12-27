import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import type { AuthorityCommands } from "./authority";
import type {
  DiscoveryCandidate,
  discoverExecutables,
} from "../host/discovery";
import type { ProductConfigurationService } from "./product";
import type { DesktopAdmission } from "../host/admission";
import type { DesktopGoCore } from "../core/host";

export type HostConfigurationCommand = Extract<
  ProductConfigurationCommand,
  { kind: `host.${string}` }
>;

/** The commands that record a Codex host as it was just measured. */
export type CodexHostCommand = Extract<
  HostConfigurationCommand,
  {
    kind:
      | "host.select-codex"
      | "host.select-discovered-codex"
      | "host.verify-codex";
  }
>;

// Main owns the mutable state and the helper definitions. Everything here is a
// late getter or callback, bound to its real receiver at call time; the module
// copies no state and constructs no owner of its own.
export type ConfigurationHostPorts = Readonly<{
  configuration: () => ProductConfigurationService | null;
  desktopGoCore: () => DesktopGoCore | null;
  desktopAdmission: Pick<DesktopAdmission, "occupied" | "reserveAdmitted">;
  authorityCommands: AuthorityCommands;
  connectorRunning: () => boolean;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  codexAgentOperationActive: () => boolean;
  selectedCodexExecutable: () => Promise<string | "cancelled" | "invalid">;
  e2eCodexExecutable: () => string | "invalid" | undefined;
  verifyCodexExecutable: (
    command: CodexHostCommand,
    executablePath: string,
    expectedDiscovery?: Readonly<{ canonicalPath: string; sha256: string }>,
  ) => Promise<ProductConfigurationResult>;
  reverifyDiscoveredCandidate: (
    kind: "codex" | "tunnel-client",
    requestedPath: string,
  ) => Promise<DiscoveryCandidate | "stale" | "declined">;
  discoverExecutables: typeof discoverExecutables;
}>;

export function createConfigurationHost(ports: ConfigurationHostPorts) {
  const {
    configuration,
    desktopGoCore,
    desktopAdmission,
    authorityCommands,
    connectorRunning,
    configurationFailure,
    codexAgentOperationActive,
    selectedCodexExecutable,
    e2eCodexExecutable,
    verifyCodexExecutable,
    reverifyDiscoveredCandidate,
    discoverExecutables,
  } = ports;

  // Go refuses a host that would change under an Agent or a running connector,
  // as it is written. Asked here first, so that no picker or probe is opened for
  // a command that would be refused.
  function hostRefusal(): ProductConfigurationResult | null {
    if (codexAgentOperationActive())
      return configurationFailure("CODEX_HOST_TASK_IN_PROGRESS");
    return connectorRunning()
      ? configurationFailure("CONNECTOR_STOP_REQUIRED")
      : null;
  }

  // Main retains parsed-command admission and its settings-availability guard.
  async function configureAdmittedHost(
    command: HostConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    switch (command.kind) {
      case "host.select-codex": {
        const refused = hostRefusal();
        if (refused) return refused;
        const selected = await selectedCodexExecutable();
        if (selected === "cancelled") {
          return configurationFailure("CODEX_HOST_PICKER_CANCELLED");
        }
        if (selected === "invalid") {
          return configurationFailure("CODEX_HOST_SELECTION_INVALID");
        }
        return verifyCodexExecutable(command, selected);
      }
      case "host.discover-codex": {
        try {
          // Discovery is read-only. The owner selects a candidate explicitly
          // before verification can change the host or Computer authority.
          // E2E discovery never scans the owner's installed Codex binaries.
          const testExecutable = e2eCodexExecutable();
          if (testExecutable === "invalid") {
            return configurationFailure("CODEX_HOST_SELECTION_INVALID");
          }
          const discovered =
            testExecutable === undefined
              ? await discoverExecutables("codex", desktopGoCore())
              : { candidates: [], searched: [], incomplete: undefined };
          return ProductConfigurationResultSchema.parse({
            ok: true,
            snapshot: configuration()!.snapshot(),
            evidence: {
              kind: "host.codex-discovery",
              candidates: discovered.candidates,
              searched: discovered.searched,
              ...(discovered.incomplete ? { incomplete: true } : {}),
            },
          });
        } catch {
          return configurationFailure("CODEX_HOST_DISCOVERY_FAILED");
        }
      }
      case "host.select-discovered-codex": {
        const refused = hostRefusal();
        if (refused) return refused;
        // A search that could not be completed offers no candidate.
        const candidate = await reverifyDiscoveredCandidate(
          "codex",
          command.path,
        ).catch(() => null);
        if (!candidate) {
          return configurationFailure("CODEX_HOST_DISCOVERY_FAILED");
        }
        if (candidate === "stale") {
          return configurationFailure("CODEX_HOST_DISCOVERY_CANDIDATE_STALE");
        }
        if (candidate === "declined") {
          return configurationFailure("CODEX_HOST_PICKER_CANCELLED");
        }
        if (!candidate.sha256) {
          return configurationFailure("CODEX_HOST_DISCOVERY_CANDIDATE_STALE");
        }
        return verifyCodexExecutable(command, candidate.path, {
          canonicalPath: candidate.path,
          sha256: candidate.sha256,
        });
      }
      case "host.verify-codex": {
        const refused = hostRefusal();
        if (refused) return refused;
        const snapshot = configuration()!.snapshot();
        if (
          snapshot.status !== "ready" ||
          !snapshot.settings.nativeHosts.codex
        ) {
          return configurationFailure("CODEX_HOST_NOT_CONFIGURED");
        }
        return verifyCodexExecutable(
          command,
          snapshot.settings.nativeHosts.codex.executablePath,
        );
      }
      case "host.clear-codex-tasks":
        if (desktopAdmission.occupied("codex-host-task")) {
          return configurationFailure("AUTHORITY_CHANGE_IN_PROGRESS");
        }
        return authorityCommands.change(command, "clearCodexRoute", {});
      case "host.remove-codex":
        const refused = hostRefusal();
        if (refused) return refused;
        return authorityCommands.change(command, "clearCodexHost", {});
    }
  }

  return Object.freeze({ configureAdmittedHost });
}
