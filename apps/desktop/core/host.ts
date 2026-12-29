import type { PublicationEvidence } from "../bridge/computer/settings";
import { randomUUID } from "node:crypto";
import type { BuildIdentity } from "../ipc/shell/identity";
import { encodeShellLaunch } from "../bridge/computer/shell.ts";
import { BridgeError } from "../bridge/errors.ts";
import { unstatedProfile } from "../bridge/handshake.ts";
import {
  copyNativeCodexReadLaunch,
  type NativeCodexReadSelection,
} from "../bridge/launch.ts";
import type { BackendLifecycleObservation } from "../bridge/lifecycle.ts";
import type { Context } from "../bridge/wire.ts";
import type { ProductSettings } from "../ipc/configuration/contract";
import {
  desktopCoreExpectation,
  readDesktopCoreDeclaration,
} from "../resources/artifact.ts";
import { AttestedCore } from "../resources/attested.ts";
import type { QualificationObserver } from "../resources/metrics.ts";
import {
  refuseInvalidFreshLaunch,
  refuseUnconfirmedPreviousDrain,
} from "./admission.ts";
import { uncleanExit, type DesktopBrowserConnection } from "./lifetime.ts";
import { qualifyPackage } from "./qualify.ts";
import { DesktopGoCore } from "./session.ts";

export { DesktopGoCore };
export {
  CORE_CLOSE_LIMIT_MS,
  type DesktopBrowserConnection,
} from "./lifetime.ts";

// Cold startup validates the selected runtime and opens retained journals before
// answering the first handshake. Ordinary RPC deadlines stay unchanged.
export const DESKTOP_CORE_STARTUP_TIMEOUT_MS = 15_000;

export type DesktopCoreSelection = Readonly<{
  // Trusted opt-in only. Ordinary Electron startup leaves this unselected;
  // saved source metadata is not native/provider qualification.
  codexRead?: NativeCodexReadSelection;
  // Compiled into this host by the exact production builder, not environment,
  // renderer data, a runtime file's own claim or a freshly measured binary hash.
  compiledArtifact: unknown;
  compiledResources?: unknown;
  // Optional, independently qualified builder input. A runtime file, renderer
  // value, or successful measurement cannot supply this release selection.
  compiledShell?: Readonly<{ support: unknown }> | undefined;
  // Captured before the new host writes its run marker. Only the exact prior
  // host's confirmed drain can clear that marker; Go terminal bytes cannot.
  previousHostDrainConfirmed: boolean;
  startupPurpose?: "fresh";
  /** Told while the engine's start still reads what it retains. */
  onStartReading?: () => void;
  build: BuildIdentity;
  artifactRoot: string;
  stateRoot: string;
  home: string;
  buildEnvironment?: "dev" | "preview" | "owner-preview" | undefined;
  /** The settings the engine shows; throws while it shows none. */
  settings: () => ProductSettings;
  /** The last shown Computer on replacement. Go selects it on initial launch. */
  computerId: () => string | undefined;
  browser: (context: Readonly<Context>) => DesktopBrowserConnection;
  onLifecycleObservation?: (observation: BackendLifecycleObservation) => void;
  // Called in the tick of the spawn: what it throws starts no process.
  beforeSpawn?: () => void;
  /** The owner's changes that the lost core before this one left open. */
  unanswered?: () => PublicationEvidence;
  onQualificationObservation?: QualificationObserver;
  /** Fires when the start is no longer wanted; see StartAbandoned. */
  abandon?: AbortSignal | undefined;
}>;

export async function startDesktopGoCore(
  selection: DesktopCoreSelection,
): Promise<DesktopGoCore> {
  const codexRead = copyNativeCodexReadLaunch(selection);
  const fresh = selection.startupPurpose === "fresh";
  refuseInvalidFreshLaunch(
    selection.startupPurpose,
    selection.previousHostDrainConfirmed,
  );
  refuseUnconfirmedPreviousDrain(
    selection.startupPurpose,
    selection.previousHostDrainConfirmed,
  );
  const expected = desktopCoreExpectation(selection);
  const computerId = selection.computerId();
  const artifact = readDesktopCoreDeclaration(selection.artifactRoot, expected);
  const shell = await qualifyPackage(selection, expected);
  const attested = new AttestedCore(artifact, {
    artifactRoot: selection.artifactRoot,
    build: expected.build,
    binary: expected.binary,
    profileId: unstatedProfile,
  });
  const hostLifetimeId = randomUUID();
  const childLaunchId = randomUUID();
  // Package attestation ran above. A version-1 profile keeps its read-only Go
  // route: its engine drops these bytes, and optional Shell adds no storage.
  const shellMetadata = shell
    ? encodeShellLaunch(shell.declaration, shell.declaration, expected, {
        hostLifetimeId,
        childLaunchId,
        appRoot: shell.bundle,
      })
    : undefined;
  // The engine opens the profile of the state directory before it serves; a
  // profile it refuses is answered to the handshake with the refusal's code.
  const client = await attested.start(DESKTOP_CORE_STARTUP_TIMEOUT_MS, {
    stateDirectory: selection.stateRoot,
    home: selection.home,
    buildEnvironment: selection.buildEnvironment,
    ownerId: "owner-desktop",
    ...(computerId === undefined ? {} : { computerId }),
    ...(fresh ? { startupMode: "fresh" as const } : {}),
    previousHostDrainConfirmed: selection.previousHostDrainConfirmed,
    hostLifetimeId,
    childLaunchId,
    ...(codexRead ? { codexRead } : {}),
    ...(selection.beforeSpawn ? { beforeSpawn: selection.beforeSpawn } : {}),
    ...(selection.onStartReading
      ? { onStartReading: selection.onStartReading }
      : {}),
    ...(shellMetadata ? { shellMetadata } : {}),
    ...(selection.onLifecycleObservation
      ? { onLifecycleObservation: selection.onLifecycleObservation }
      : {}),
    ...(selection.abandon ? { abandon: selection.abandon } : {}),
  });
  let host: DesktopGoCore;
  try {
    // A version-1 profile says it takes none and keeps its read-only route.
    const mutations = client.verifiedProfileMutations;
    host = new DesktopGoCore(
      client,
      selection.settings,
      (ack) => attested.completeRetirement(ack),
      mutations,
      selection.build.buildId,
      mutations && shellMetadata !== undefined,
      fresh,
    );
  } catch (error) {
    await client.close();
    throw error;
  }
  try {
    await host.publishStarted(selection.unanswered?.());
    host.connectBrowser(selection.browser(client.verifiedContext));
    return host;
  } catch (error) {
    // A refusal an engine that is still there gave stays one, also where the
    // cleanup then had to kill it. Of an engine already gone the refusal only
    // says that nothing was sent, and the cleanup says how it ended.
    const refused =
      host.backendAvailable &&
      error instanceof BridgeError &&
      error.state === "refused";
    await host.abortStartup().catch((cleanup: unknown) => {
      if (!refused || !uncleanExit(cleanup)) throw cleanup;
    });
    throw error;
  }
}

// A read-only start before moving an interrupted run's history. The actual
// launch checks the document again before opening its native profile.
export async function checkSavedSettings(
  selection: Pick<
    DesktopCoreSelection,
    "compiledArtifact" | "build" | "artifactRoot" | "stateRoot"
  >,
): Promise<void> {
  const expected = desktopCoreExpectation(selection);
  const artifact = readDesktopCoreDeclaration(selection.artifactRoot, expected);
  const probe = new AttestedCore(artifact, {
    artifactRoot: selection.artifactRoot,
    build: expected.build,
    binary: expected.binary,
    profileId: "settings-check",
  });
  const client = await probe.start(
    DESKTOP_CORE_STARTUP_TIMEOUT_MS,
    undefined,
    selection.stateRoot,
  );
  await client.close();
}
