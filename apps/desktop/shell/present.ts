import { windowAllClosedAction } from "../window/policy";

/** What an ordinary launch shows before any owner starts. */
export function presentLaunch(
  ports: Readonly<{
    platform: NodeJS.Platform;
    setDockIcon: () => void;
    showStartupSplash: () => void;
  }>,
): void {
  if (ports.platform === "darwin") {
    try {
      ports.setDockIcon();
    } catch {
      // An icon that cannot be read ends nothing: the lease and package checks
      // behind it say what is wrong with the installation.
    }
  }
  // Ordinary owner launch only: show a window at once while Go core,
  // settings, journals and task state start. Tests and background
  // launches keep their existing window policy.
  ports.showStartupSplash();
}

/**
 * Admission runs behind the splash. A refused one shows its failure alone; where
 * closing the last window quits, the splash stays, so that no Quit begins under
 * the failure.
 */
export async function admitBehindSplash<Admitted>(
  ports: Readonly<{
    platform: NodeJS.Platform;
    admit: () => Promise<Admitted>;
    closeStartupSplash: () => void;
  }>,
): Promise<Admitted> {
  try {
    return await ports.admit();
  } catch (error) {
    if (windowAllClosedAction(ports.platform) !== "quit")
      ports.closeStartupSplash();
    throw error;
  }
}
