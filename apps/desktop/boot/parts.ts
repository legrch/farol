export type DesktopParts = Readonly<{
  announceQuit: (drained: boolean, restart: boolean) => boolean;
}>;
