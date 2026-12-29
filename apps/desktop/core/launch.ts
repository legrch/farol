import type { ProductConfigurationService } from "../configuration/product";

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

/** For the first core: the Computer of the saved file, or none. */
export function launchSettings(
  configuration: Pick<ProductConfigurationService, "snapshot" | "launch">,
): CoreSettings {
  return {
    settings: shownSettings(configuration),
    computerId: () => {
      const read = configuration.launch();
      return read.kind === "saved"
        ? read.settings.computer.computerId
        : undefined;
    },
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
 * link, in that order, then the one settings record that waits for the core.
 * Nothing runs without a compiled declaration or over a file that cannot be
 * read. Without a file the core makes the settings.
 */
export async function launchGoCore(
  ports: Readonly<{
    compiled: unknown;
    configuration: Pick<ProductConfigurationService, "snapshot" | "launch">;
    start: (settings: CoreSettings) => Promise<void>;
    audit: () => Promise<void>;
    /** Throws once Quit has begun; see host/startup/sequence. */
    proceed: () => void;
    environment: string;
    buildId: string;
    shellAvailable: () => boolean;
    info: (line: string) => void;
    connectSettings: () => Promise<void>;
    /** The first write over the attached core; see captureLiveAttachment. */
    capture: () => Promise<unknown>;
  }>,
): Promise<void> {
  // Configuration faults remain observable in the recovery UI. Over one, do
  // not provision or start a Go profile.
  // Selected Go operations still refuse when their host is unavailable.
  if (ports.compiled === null || ports.configuration.launch().kind === "fault")
    return;
  await ports.start(launchSettings(ports.configuration));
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
  await ports.capture();
}
