import { BridgeError } from "./bridge/errors";
import { settingsRefusal } from "./bridge/channel/handshake";
import type { ProductConfigurationService } from "../settings/product";

type Settings = Extract<
  ReturnType<ProductConfigurationService["snapshot"]>,
  { status: "ready" }
>["settings"];

/** What a core is given of the settings. */
export type CoreSettings = Readonly<{
  /** The settings of the moment; throws while none are shown. */
  settings: () => Settings;
  /** The Computer its start names, asked as it starts. */
  computerId: () => string | undefined;
}>;

function shownSettings(
  configuration: Pick<ProductConfigurationService, "snapshot">,
): () => Settings {
  return () => {
    const snapshot = configuration.snapshot();
    if (snapshot.status !== "ready") throw new Error("SETTINGS_UNAVAILABLE");
    return snapshot.settings;
  };
}

/** For the first core: Go selects the Computer before opening the profile. */
export function launchSettings(
  configuration: Pick<ProductConfigurationService, "snapshot">,
): CoreSettings {
  return {
    settings: shownSettings(configuration),
    computerId: () => undefined,
  };
}

/** For a core in place of a lost one: the Computer the lost one showed. */
export function restartSettings(
  configuration: Pick<ProductConfigurationService, "snapshot">,
): CoreSettings {
  const settings = shownSettings(configuration);
  return { settings, computerId: () => settings().computer.computerId };
}

/**
 * Brings the Go core up at startup: the process, its audit and its settings
 * link, in that order, then what has to be read from them first.
 * Go refuses an unreadable document and provisions the first one.
 */
export async function launchGoCore(
  ports: Readonly<{
    compiled: unknown;
    configuration: Pick<ProductConfigurationService, "snapshot">;
    start: (settings: CoreSettings) => Promise<boolean | void>;
    audit: () => Promise<void>;
    /** Throws once Quit has begun; see host/startup/sequence. */
    proceed: () => void;
    environment: string;
    buildId: string;
    shellAvailable: () => boolean;
    info: (line: string) => void;
    connectSettings: () => Promise<void>;
    /** Reads the attached core's settings before any owner starts over them. */
    capture: () => void;
  }>,
): Promise<void> {
  if (ports.compiled === null) return;
  if ((await ports.start(launchSettings(ports.configuration))) === false)
    return;
  ports.proceed();
  await ports.audit();
  ports.proceed();
  if (ports.environment === "dev")
    ports.info(
      "FAROL_DEV_SHELL:" +
        JSON.stringify({
          schema: 1,
          buildId: ports.buildId,
          available: ports.shellAvailable(),
        }),
    );
  await ports.connectSettings();
  ports.proceed();
  ports.capture();
}

// A settings refusal can be shown by the recovery window without an engine.
// Every other failure keeps the startup boundary's existing notice.
export async function launchOwner<T>(
  configuration: Pick<ProductConfigurationService, "refused">,
  start: () => Promise<T | null>,
  follow: (core: T) => void,
): Promise<boolean> {
  let core: T | null;
  try {
    core = await start();
  } catch (error) {
    if (
      !(error instanceof BridgeError) ||
      error.state !== "refused" ||
      !settingsRefusal(error.code)
    )
      throw error;
    configuration.refused(error);
    return false;
  }
  if (core === null) return false;
  follow(core);
  return true;
}
