import type { DesktopGoCore } from "./host";
import type { ProductConfigurationService } from "../configuration/product";

// The Go core's settings document at startup: the one configuration service
// asks its changes of the core and shows its states. Main keeps the owners, the
// startup boundary around this call and every identity: the configuration, core
// and window are late getters compared at call time, never copied. A write Go
// made on its own is told to the renderer only while the same owner, the same
// core and the same live window are still current and admission is open; a
// renderer that cannot be reached changes nothing.

export type SettingsOwner = Pick<
  ProductConfigurationService,
  "attachDocuments" | "replaceDocuments"
>;

export type SettingsCore = Pick<DesktopGoCore, "documents">;

export type SettingsWindow = Readonly<{
  isDestroyed: () => boolean;
  webContents: Readonly<{ send: (channel: string) => void }>;
}>;

export type GoSettingsPorts = Readonly<{
  configuration: () => SettingsOwner | null;
  core: () => SettingsCore | null;
  window: () => SettingsWindow | null;
  admissionClosed: () => boolean;
  configurationChanged: string;
}>;

export function connectGoSettings(ports: GoSettingsPorts): void {
  const owner = ports.configuration()!;
  const core = ports.core()!;
  owner.attachDocuments(core.documents, teller(ports, owner, core));
}

/** The same for a core started in place of a lost one. */
export function reconnectGoSettings(ports: GoSettingsPorts): Promise<void> {
  const owner = ports.configuration()!;
  const core = ports.core()!;
  return owner.replaceDocuments(core.documents, teller(ports, owner, core));
}

// Tells the window of a write Go made by itself.
function teller(
  ports: GoSettingsPorts,
  settingsOwner: SettingsOwner,
  settingsCore: SettingsCore,
): () => void {
  return () => {
    const window = ports.window();
    if (
      ports.configuration() === settingsOwner &&
      ports.core() === settingsCore &&
      !ports.admissionClosed() &&
      window &&
      !window.isDestroyed()
    ) {
      try {
        window.webContents.send(ports.configurationChanged);
      } catch {
        // Renderer delivery must not disturb the wait for the next state.
      }
    }
  };
}
