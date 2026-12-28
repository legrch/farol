import type { BuildIdentity } from "../../../src/pkg/build-info/identity";
import { StartAbandoned } from "../bridge/abandon";
import type { SettingsDocumentChange } from "../bridge/wire";
import type { createInstalledUpdateHost } from "../update/host";
import type {
  DesktopCoreSelection,
  DesktopGoCore,
  startDesktopGoCore,
} from "./host";
import { desktopCoreArtifactRoot, desktopDevShellImageMatches } from "./layout";
import { observeOperation } from "../operations/observe";
import type { OperationsStore } from "../operations/store";
import type { CoreReporters } from "./report";

// Starting the one Go core: the observed Setup operation and the argument
// object the host launch receives. Main keeps the `desktopGoCore` owner, the
// startup boundary around this call and everything before and after it. Every
// `let` of main's startup is a late getter here; the compiled constants, the
// build identity and the update host are shared by reference. The chat browser
// callback is chat wiring and arrives as a port. Nothing here retries: a
// refused or unknown start is thrown to the boundary, never started again.

export type GoCoreStartPorts = Readonly<{
  startDesktopGoCore: typeof startDesktopGoCore;
  operationsStore: () => Pick<OperationsStore, "record">;
  compiledArtifact: DesktopCoreSelection["compiledArtifact"];
  compiledResources: DesktopCoreSelection["compiledResources"];
  compiledShell: DesktopCoreSelection["compiledShell"];
  runtimeEnvironment: "dev" | "preview" | "owner-preview";
  directory: string;
  executablePath: () => string;
  realpathSync: (path: string) => string;
  // Read inside the start, as main read its own flag there.
  freshStartup: () => boolean;
  previousHostAdmissionReady: boolean;
  buildIdentity: BuildIdentity;
  installedUpdates: Pick<
    ReturnType<typeof createInstalledUpdateHost>,
    "resourcesOrigin"
  >;
  stateRoot: string;
  home: () => string;
  /** Says that a launch still reads; see the splash, which no restart has. */
  reading?: () => void;
  /** The desktop launcher's inherited pipes, if it passed any. */
  desktopLifetime?(): readonly [number, number] | undefined;
  settings: DesktopCoreSelection["settings"];
  computerId: DesktopCoreSelection["computerId"];
  reportOwnedBackendLifecycle: CoreReporters["reportOwnedBackendLifecycle"];
  reportQualificationObservation: CoreReporters["reportQualificationObservation"];
  browser: DesktopCoreSelection["browser"];
  /** Asked at the spawn of a restart, and told that a child ended. */
  watch?:
    | Readonly<{
        spawning: () => void;
        exited: () => void;
        /** The owner's changes that the lost core left open. */
        unanswered: readonly SettingsDocumentChange[];
      }>
    | undefined;
  /** Quit's signal: a start under way is given up. */
  abandon: AbortSignal;
}>;

function startObservedDesktopGoCore(
  ports: Pick<GoCoreStartPorts, "startDesktopGoCore" | "operationsStore">,
  selection: DesktopCoreSelection,
): Promise<DesktopGoCore> {
  return observeOperation(
    ports.operationsStore(),
    { source: "Setup", kind: "hub.start", target: {} },
    () => ports.startDesktopGoCore(selection),
  );
}

// Where the launched executable is declared: an installed update runs from its
// own directory.
export function coreArtifactRoot(
  ports: Pick<
    GoCoreStartPorts,
    "installedUpdates" | "directory" | "runtimeEnvironment"
  >,
): string {
  return desktopCoreArtifactRoot(
    ports.installedUpdates.resourcesOrigin?.execution.directory ??
      ports.directory,
    ports.runtimeEnvironment,
  );
}

/**
 * The started core, or null when Quit gave the start up and nothing is left of
 * it. A start given up that may have left something is a failed one.
 */
export function startGoCore(
  ports: GoCoreStartPorts,
): Promise<DesktopGoCore | null> {
  const fresh = ports.freshStartup();
  const { watch, reportOwnedBackendLifecycle } = ports;
  const desktopLifetime = ports.desktopLifetime?.();
  return startObservedDesktopGoCore(ports, {
    abandon: ports.abandon,
    compiledArtifact: ports.compiledArtifact,
    compiledResources: ports.compiledResources,
    // Legacy preview entrypoints retain File tools, but never qualify Shell
    // against a different copy of the code actually executing this host.
    compiledShell:
      ports.runtimeEnvironment === "dev" &&
      !desktopDevShellImageMatches(
        ports.realpathSync(ports.directory),
        ports.realpathSync(ports.executablePath()),
      )
        ? undefined
        : ports.compiledShell,
    previousHostDrainConfirmed: fresh
      ? false
      : ports.previousHostAdmissionReady,
    // The core's own fresh start passes an inherited Stop of the launch root.
    ...(fresh ? { startupPurpose: "fresh" as const } : {}),
    build: ports.buildIdentity,
    // The attested path must remain immutable through spawn and lifetime.
    // Shared installation paths are writable by other administrator accounts.
    artifactRoot: coreArtifactRoot(ports),
    stateRoot: ports.stateRoot,
    home: ports.home(),
    ...(ports.reading && !watch ? { onStartReading: ports.reading } : {}),
    ...(desktopLifetime ? { desktopLifetime } : {}),
    settings: ports.settings,
    computerId: ports.computerId,
    onLifecycleObservation: watch
      ? (observation) => {
          reportOwnedBackendLifecycle(observation);
          if (observation.event === "child-close") watch.exited();
        }
      : reportOwnedBackendLifecycle,
    ...(ports.runtimeEnvironment === "dev" || process.env.FAROL_E2E === "1"
      ? {
          onQualificationObservation: ports.reportQualificationObservation,
        }
      : {}),
    browser: ports.browser,
    ...(watch
      ? { beforeSpawn: watch.spawning, unanswered: watch.unanswered }
      : {}),
  }).catch((error: unknown) => {
    if (error instanceof StartAbandoned && error.clean) return null;
    throw error;
  });
}
