import type { PublicationEvidence } from "./bridge/computer/settings";
import type { BuildIdentity } from "../ipc/shell/identity";
import { StartAbandoned } from "./bridge/process/abandon";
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
// `let` of main's startup is a late getter here; the compiled constants and the
// build identity are shared by reference. The chat browser callback is chat
// wiring and arrives as a port. Nothing here retries: a refused or unknown
// start is thrown to the boundary, never started again.

export type GoCoreStartPorts = Readonly<{
  startDesktopGoCore: typeof startDesktopGoCore;
  operationsStore: () => Pick<OperationsStore, "record">;
  compiledArtifact: DesktopCoreSelection["compiledArtifact"];
  compiledResources: DesktopCoreSelection["compiledResources"];
  compiledShell: DesktopCoreSelection["compiledShell"];
  buildEnvironment: "dev" | "preview" | "owner-preview";
  runtimeEnvironment: "dev" | "preview" | "owner-preview";
  directory: string;
  executablePath: () => string;
  realpathSync: (path: string) => string;
  // Read inside the start, as main read its own flag there.
  freshStartup: () => boolean;
  previousHostAdmissionReady: boolean;
  buildIdentity: BuildIdentity;
  stateRoot: string;
  home: () => string;
  trustedTemp: () => string;
  /** Says that a launch still reads; see the splash, which no restart has. */
  reading?: () => void;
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
        unanswered: () => PublicationEvidence;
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

export function coreArtifactRoot(
  ports: Pick<GoCoreStartPorts, "directory" | "runtimeEnvironment">,
): string {
  return desktopCoreArtifactRoot(ports.directory, ports.runtimeEnvironment);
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
  return startObservedDesktopGoCore(ports, {
    abandon: ports.abandon,
    codexRead: { hostId: "codex", trustedTemp: ports.trustedTemp() },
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
    artifactRoot: coreArtifactRoot(ports),
    stateRoot: ports.stateRoot,
    home: ports.home(),
    buildEnvironment: ports.buildEnvironment,
    ...(ports.reading && !watch ? { onStartReading: ports.reading } : {}),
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
