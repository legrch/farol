/** What an ordinary launch shows before any owner starts. */
export function presentLaunch(
  ports: Readonly<{
    platform: NodeJS.Platform;
    setDockIcon: () => void;
    showStartupSplash: () => void;
  }>,
): void {
  if (ports.platform === "darwin") {
    ports.setDockIcon();
  }
  // Ordinary owner launch only: show a window at once while Go core,
  // settings, journals and task state start. Tests and background
  // launches keep their existing window policy.
  ports.showStartupSplash();
}
