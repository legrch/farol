import type { ConfigurationAssemblyPorts } from "../configuration/assembly";
import type { createInstalledUpdateHost } from "../update/host";

// The module classes and functions the composition is lent. Application code
// does not import module internals, so the entry point imports them and hands
// them over; the types come from the ports that consume them.

type Updates = Parameters<typeof createInstalledUpdateHost>[0];

export type DesktopParts = Readonly<
  Pick<
    ConfigurationAssemblyPorts,
    | "SharedCodexProxyHost"
    | "ReadCodexModelCatalogue"
    | "PhysicalCodexHandoffAuthority"
    | "exactProject"
  > & {
    createDesktopHelperLifetime: Updates["createHelperLifetime"];
    announceDrainedQuit: () => boolean;
    updateIdleCheckMs: number;
  }
>;
