import fs from "node:fs";
import path from "node:path";
import type { DesktopIdentity } from "./channel.ts";

/** The app-data root has already passed desktopAppDataPath's E2E proof. */
export function desktopUserDataPath(
  identity: DesktopIdentity,
  options: Readonly<{
    enabled: boolean;
    override: string | undefined;
    devProfileArguments?: readonly string[];
  }>,
): string {
  if (identity.environment === "dev") {
    // This is a profile assertion, not Chromium's storage-selection switch.
    // Chromium creates --user-data-dir before our fresh-review admission runs.
    const assertions =
      options.devProfileArguments?.filter((argument) =>
        argument.startsWith("--farol-dev-user-data-dir"),
      ) ?? [];
    if (
      (options.override && options.override !== identity.userData) ||
      assertions.length > 1 ||
      (assertions.length === 1 &&
        assertions[0] !== `--farol-dev-user-data-dir=${identity.userData}`)
    )
      throw new Error("DESKTOP_DEV_USER_DATA_MISMATCH");
    return identity.userData;
  }
  if (
    !options.enabled ||
    identity.environment !== "preview" ||
    options.override === undefined ||
    options.override === ""
  ) {
    return identity.userData;
  }
  const override = options.override;
  const root = path.dirname(path.dirname(identity.userData));
  if (
    override !== identity.userData &&
    !["user-data", "Farol user-data"].some(
      (name) => override === path.join(root, name),
    )
  ) {
    throw new Error("DESKTOP_E2E_USER_DATA_INVALID");
  }
  try {
    const info = fs.lstatSync(override);
    if (
      !info.isDirectory() ||
      info.isSymbolicLink() ||
      fs.realpathSync(override) !==
        path.join(fs.realpathSync(root), path.relative(root, override))
    ) {
      throw new Error("DESKTOP_E2E_USER_DATA_INVALID");
    }
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
  }
  return override;
}
