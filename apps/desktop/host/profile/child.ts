import path from "node:path";
import type { DesktopEnvironment, DesktopIdentity } from "./channel.ts";

export function codexChildHomePath(
  environment: DesktopEnvironment,
  privateCodexHome: string,
  configuredCodexHome: string | undefined,
): string | undefined {
  if (!path.isAbsolute(privateCodexHome) || privateCodexHome.includes("\0")) {
    throw new Error("DESKTOP_CODEX_HOME_INVALID");
  }
  if (environment !== "preview") return privateCodexHome;
  return configuredCodexHome !== undefined &&
    path.isAbsolute(configuredCodexHome) &&
    !configuredCodexHome.includes("\0")
    ? configuredCodexHome
    : undefined;
}

// Model configuration follows build authority; Dev and owner Preview stay private.
export function desktopCodexConfigPath(
  buildEnvironment: DesktopEnvironment,
  identity: DesktopIdentity,
  nativeHome: string,
): string {
  return path.join(
    buildEnvironment !== "preview"
      ? identity.codexHome
      : path.join(nativeHome, ".codex"),
    "config.toml",
  );
}

export function desktopCodexChildHomes(
  buildEnvironment: DesktopEnvironment,
  identity: DesktopIdentity,
  nativeHome: string,
  configuredCodexHome: string | undefined,
): Readonly<{ codexHomePath: string | undefined; processHomePath: string }> {
  return {
    codexHomePath: codexChildHomePath(
      buildEnvironment,
      identity.codexHome,
      configuredCodexHome,
    ),
    processHomePath:
      buildEnvironment !== "preview"
        ? path.join(identity.userData, "farol-private", "process-home")
        : nativeHome,
  };
}
