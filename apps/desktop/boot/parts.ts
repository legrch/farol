// The module classes and functions the composition is lent. Application code
// does not import module internals, so the entry point imports them and hands
// them over; the types come from the ports that consume them.

export type DesktopParts = Readonly<{
  desktopLifetimePipes: () => readonly [number, number] | undefined;
  announceDrainedQuit: () => boolean;
  updateIdleCheckMs: number;
}>;
