import type { ConfigurationAssemblyPorts } from "../configuration/assembly";

// The module classes and functions the composition is lent. Application code
// does not import module internals, so the entry point imports them and hands
// them over; the types come from the ports that consume them.

export type DesktopParts = Readonly<
  Pick<
    ConfigurationAssemblyPorts,
    "SharedCodexProxyHost" | "PhysicalCodexHandoffAuthority" | "exactProject"
  > & {
    desktopLifetimePipes: () => readonly [number, number] | undefined;
    announceDrainedQuit: () => boolean;
    updateIdleCheckMs: number;
  }
>;
