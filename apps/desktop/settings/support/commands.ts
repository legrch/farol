import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../ipc/configuration/contract";
import type { BuildIdentity } from "../../ipc/shell/identity";
import type { ChatGptRoute } from "../../chatgpt/route";
import { onboardingHelpUrl } from "./help";
import type { ProductConfigurationService } from "../product";
import type { SupportHostFacts } from "./facts";
import type { SetupCompletionContext } from "../../ipc/computer/completion";
import type {
  ConnectionRuntime,
  ConnectionStatusView,
} from "../../ipc/computer/status";
import { ExportUnsentError } from "../../engine/bridge/computer/evidence";
import type {
  SupportExportRequest,
  SupportExportResponse,
} from "../../engine/bridge/wire";
import type { DesktopGoCore } from "../../engine/host";
import type { DesktopAdmission } from "../../host/admission";
import type { OperationsStore } from "../../operations/store";

export type SupportConfigurationCommand = Extract<
  ProductConfigurationCommand,
  {
    kind:
      | "onboarding.open-help"
      | "support.export"
      | "claude"
      | "general.update"
      | "setup.progress";
  }
>;

type SetupRoute = Pick<
  ChatGptRoute,
  "observeSignInStatus" | "isCurrentSignInStatus"
>;

// Main owns the mutable state and the helper definitions. Everything here is a
// late getter or callback, bound to its real receiver at call time; the module
// copies no state and constructs no owner of its own. `buildIdentity` and the
// task failure map are `const` in main and are shared by reference.
export type ConfigurationSupportPorts = Readonly<{
  configuration: () => ProductConfigurationService | null;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  openExternal: (url: string) => Promise<void>;
  selectedSupportExportTarget: () => Promise<string | null>;
  productTasksState: () => Readonly<{ tasks: readonly unknown[] }>;
  operationsStore: () => Pick<OperationsStore, "flush" | "own">;
  // Go's report writer: the core's, and without one the bundled executable.
  desktopGoCore: () => Pick<DesktopGoCore, "exportSupport"> | null;
  supportWithoutCore: (
    body: SupportExportRequest,
  ) => Promise<SupportExportResponse>;
  buildIdentity: BuildIdentity;
  runtimeState: () => "starting" | "ready";
  runtime: () => Readonly<{ identity: string | null }> | null;
  // What ended, and on what: see ./facts.
  hostFacts: () => SupportHostFacts;
  taskSurfaceFailures: Readonly<{ size: number }>;
  chatGptRoute: () => SetupRoute | null;
  setupSignInCheck: () => SetupCompletionContext["signInCheck"];
  /** What this core observes of the connector, and what its server answers. */
  connectionRuntime: () => ConnectionRuntime;
  connectionTransport: () => ConnectionStatusView["state"];
  desktopAdmission: Pick<DesktopAdmission, "closed" | "occupied">;
  /** Whether this window asked for a change that is not answered yet. */
  authorityChanging: () => boolean;
}>;

export function createConfigurationSupport(ports: ConfigurationSupportPorts) {
  const {
    configuration,
    configurationFailure,
    openExternal,
    selectedSupportExportTarget,
    productTasksState,
    operationsStore,
    desktopGoCore,
    supportWithoutCore,
    buildIdentity,
    runtimeState,
    runtime,
    hostFacts,
    taskSurfaceFailures,
    chatGptRoute,
    setupSignInCheck,
    connectionRuntime: observedRuntime,
    connectionTransport,
    desktopAdmission,
    authorityChanging,
  } = ports;

  // Only where there is no core, or the command never left for it, does the
  // bundled executable write: after any other failure the core's file may be
  // there.
  async function written(
    body: SupportExportRequest,
  ): Promise<SupportExportResponse & { withoutCore?: true }> {
    const core = desktopGoCore();
    if (core) {
      try {
        return await core.exportSupport(body);
      } catch (error) {
        if (!(error instanceof ExportUnsentError)) throw error;
      }
    }
    return { ...(await supportWithoutCore(body)), withoutCore: true };
  }

  // The file is written by now: an answer that cannot be shown leaves the owner
  // to look at it, not to take it for unsaved.
  function exported(receipt: unknown): ProductConfigurationResult {
    try {
      return ProductConfigurationResultSchema.parse({
        ok: true,
        snapshot: configuration()?.snapshot() ?? {
          status: "error",
          error: "SETTINGS_READ_FAILED",
        },
        evidence: { kind: "support.exported", ...(receipt as object) },
      });
    } catch {
      return configurationFailure("SUPPORT_EXPORT_OUTCOME_UNKNOWN");
    }
  }

  // Main retains parsed-command admission and its settings-availability guard,
  // so `configuration()` is present for every command that reaches here but the
  // support export.
  async function configureAdmittedSupport(
    command: SupportConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    switch (command.kind) {
      case "onboarding.open-help": {
        try {
          await openExternal(onboardingHelpUrl(command.destination));
          return ProductConfigurationResultSchema.parse({
            ok: true,
            snapshot: configuration()!.snapshot(),
          });
        } catch {
          return configurationFailure("ONBOARDING_HELP_OPEN_FAILED");
        }
      }
      case "support.export": {
        try {
          const target = await selectedSupportExportTarget();
          if (target === null) {
            return configurationFailure("SUPPORT_EXPORT_CANCELLED");
          }
          // What was recorded last still waits to be sent, and may be why the
          // report is wanted. A log that does not take it holds up nothing.
          await operationsStore().flush(1000);
          const own = operationsStore().own();
          const identity = runtime()?.identity ?? null;
          const { electron, chrome } = process.versions;
          const { buildVersion, ...build } = buildIdentity;
          // Only what Go does not know: it reads the log and the settings.
          const receipt = await written({
            target,
            generatedAt: new Date().toISOString(),
            build: {
              ...build,
              ...(buildVersion === undefined ? {} : { buildVersion }),
            },
            runtimeState: runtimeState(),
            ...(identity === null ? {} : { runtimeIdentity: identity }),
            nativeFilesystem: true,
            nativeAgent: false,
            liveProvider: false,
            node: process.versions.node,
            ...(electron === undefined ? {} : { electron }),
            ...(chrome === undefined ? {} : { chrome }),
            tasksTotal: productTasksState().tasks.length,
            tasksRunning: 0,
            tasksWaiting: 0,
            tasksFailed: taskSurfaceFailures.size,
            writer: own.writer,
            ...own.counters,
            activeLifecycles: own.activeLifecycleIds.map((id) => ({ id })),
            ...hostFacts(),
          });
          return exported(receipt);
        } catch (error) {
          const code = error instanceof Error ? error.message : null;
          return configurationFailure(
            code === "SUPPORT_EXPORT_TOO_LARGE" ||
              code === "SUPPORT_EXPORT_OUTCOME_UNKNOWN"
              ? code
              : "SUPPORT_EXPORT_FAILED",
          );
        }
      }
      case "claude":
        return ProductConfigurationResultSchema.parse(
          await configuration()!.updateClaude(command.choice, command.revision),
        );
      case "general.update":
        return ProductConfigurationResultSchema.parse(
          await configuration()!.updateGeneral({
            openAtLaunch: command.openAtLaunch,
            sidebarDefault: command.sidebarDefault,
            activityDetail: command.activityDetail,
          }),
        );
      case "setup.progress": {
        const route = chatGptRoute();
        const check = setupSignInCheck();
        // Read only the existing document. No sign-in or provider effect is retried.
        const observation = command.dismissed
          ? await route?.observeSignInStatus().catch(() => null)
          : null;
        return ProductConfigurationResultSchema.parse(
          await configuration()!.setSetupJourney(
            { currentStep: command.currentStep, dismissed: command.dismissed },
            // A page that moved on, and one beside work under way, is not seen.
            () =>
              observation != null &&
              // Both may have changed during the read above.
              observedRuntime() === "running" &&
              connectionTransport() !== "action_required" &&
              runtimeState() === "ready" &&
              !desktopAdmission.closed() &&
              !desktopAdmission.occupied("connector-task") &&
              !authorityChanging() &&
              chatGptRoute() === route &&
              setupSignInCheck() === check &&
              route?.isCurrentSignInStatus(observation) === true
                ? {
                    state: observation.state,
                    binding: observation.binding,
                    check,
                  }
                : null,
          ),
        );
      }
    }
  }

  return Object.freeze({ configureAdmittedSupport });
}
