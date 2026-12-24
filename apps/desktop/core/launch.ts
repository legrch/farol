import type { ProductConfigurationService } from "../configuration/product";

type Settings = Extract<
  ReturnType<ProductConfigurationService["snapshot"]>,
  { status: "ready" }
>["settings"];

/** The settings of the moment a core is started or asks for them. */
export function launchSettings(
  configuration: Pick<ProductConfigurationService, "snapshot">,
): () => Settings {
  return () => {
    const snapshot = configuration.snapshot();
    if (snapshot.status !== "ready") throw new Error("SETTINGS_UNAVAILABLE");
    return snapshot.settings;
  };
}

/**
 * Brings the Go core up at startup: the process, its audit and its settings
 * link, in that order, then the one settings record that waits for the core.
 * Nothing runs without a compiled declaration and ready settings.
 */
export async function launchGoCore(
  ports: Readonly<{
    compiled: unknown;
    configuration: Pick<ProductConfigurationService, "snapshot">;
    start: (settings: () => Settings) => Promise<void>;
    audit: () => Promise<void>;
    /** Throws once Quit has begun; see host/sequence. */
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
  // Configuration faults remain observable in the recovery UI. Without the
  // configured Computer identity, do not provision or start a Go profile.
  // Selected Go operations still refuse when their host is unavailable.
  if (
    ports.compiled === null ||
    ports.configuration.snapshot().status !== "ready"
  )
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
