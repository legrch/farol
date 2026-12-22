import type { ProductConfigurationService } from "../../../src/apps/desktop/product-configuration";

type Settings = Extract<
  ReturnType<ProductConfigurationService["snapshot"]>,
  { status: "ready" }
>["settings"];

/**
 * Brings the Go core up at startup: the process, its audit and its settings
 * link, in that order. Nothing runs without a compiled declaration and ready
 * settings.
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
  await ports.start(() => {
    const snapshot = ports.configuration.snapshot();
    if (snapshot.status !== "ready") throw new Error("SETTINGS_UNAVAILABLE");
    return snapshot.settings;
  });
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
}
