import { execFile } from "node:child_process";
import os from "node:os";
import path from "node:path";
import { promisify } from "node:util";

export type { InstalledAppLocation } from "./request";
export {
  INSTALLED_SLOT_BINDING_FILE,
  installedSlotBindingBytes,
} from "./binding";

const APP_NAME = "Farol.app";
const execFileAsync = promisify(execFile);

/** Capture once while the exact installed app process is still alive. */
export async function captureInstalledProcessStart(
  pid: number,
): Promise<string> {
  if (!Number.isSafeInteger(pid) || pid <= 1)
    throw new Error("INSTALLED_UPDATE_PID_INVALID");
  const { stdout, stderr } = await execFileAsync(
    "/bin/ps",
    ["-p", String(pid), "-o", "lstart="],
    {
      timeout: 3000,
      maxBuffer: 4096,
      env: { PATH: "/usr/bin:/bin", LC_ALL: "C" },
    },
  );
  if (stderr || !stdout.trim()) throw new Error("INSTALLED_UPDATE_PID_UNKNOWN");
  return stdout.trim();
}

/** Select only the trusted running resources directory, without filesystem guessing. */
export function installedFarolSlot(resourcesDirectory?: string): string {
  const user = os.userInfo();
  if (
    user.uid !== process.geteuid?.() ||
    !path.isAbsolute(user.homedir) ||
    path.normalize(user.homedir) !== user.homedir ||
    user.homedir === "/"
  )
    throw new Error("INSTALLED_UPDATE_SLOT_INVALID");
  const legacy = path.join(user.homedir, "Applications", APP_NAME);
  if (resourcesDirectory === undefined) return legacy;
  for (const slot of ["/Applications/Farol.app", legacy])
    if (resourcesDirectory === path.join(slot, "Contents/Resources/app"))
      return slot;
  throw new Error("INSTALLED_UPDATE_SLOT_INVALID");
}
