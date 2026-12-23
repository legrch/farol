import { BridgeError } from "../bridge/client";
import type { ProductSettings } from "../../../src/pkg/product-settings/contract";

// The questions the desktop still asks Go about a settings document: what it
// sends of it and what it gets back. Changes are not decided here: Go makes
// them itself.

/** One change of the closed set Go answers. `now` is this process's clock. */
export type SettingsChange = Readonly<
  { now?: string } & (
    | {
        kind:
          | "add"
          | "remove"
          | "exclude"
          | "access"
          | "history"
          | "rename"
          | "commands"
          | "policy"
          | "check"
          | "bind"
          | "verify"
          | "uncertain"
          | "drift";
        input: object;
      }
    | {
        kind:
          | "selectClient"
          | "selectTunnel"
          | "recordCredential"
          | "beginCredential"
          | "completeCredential"
          | "releaseCredential"
          | "selectApp"
          | "observeRuntime"
          | "prepareChallenge"
          | "attach"
          | "recordPending"
          | "clearPending"
          | "publishStop"
          | "capture";
        input: object;
      }
    // Questions: their answers are no patch of the document.
    | { kind: "resume" | "resumable"; input: object }
  )
>;

/** A refusal is Go's: the settings are unchanged. */
export type SettingsRuling = Readonly<
  { status: "answered"; patch: string } | { status: "refused"; code: string }
>;

/**
 * Asks Go about one revision. It rejects when there is no usable answer; the
 * rules are pure, so nothing was written then either.
 */
export type SettingsRules = (
  revision: number,
  facts: string,
  command: string,
) => Promise<SettingsRuling>;

/** Go's rules, each answer bound to the core it was asked of. */
export function coreSettingsRules(
  desktopGoCore: () => Readonly<{ ruleSettings: SettingsRules }> | null,
): SettingsRules {
  return async (revision, facts, command) => {
    const core = desktopGoCore();
    if (!core)
      throw new BridgeError("unavailable", "host_settings_policy_unavailable");
    const ruling = await core.ruleSettings(revision, facts, command);
    if (desktopGoCore() !== core)
      throw new BridgeError("unavailable", "host_settings_policy_changed");
    return ruling;
  };
}

// The facts of one revision, under the names the file stores. A folder's
// continuity and the pending edit have owners of their own.
export function settingsFacts(settings: ProductSettings): string {
  const { computerId, generation, name, commands, filePolicy, workspaces } =
    settings.computer;
  return JSON.stringify({
    revision: settings.revision,
    computer: {
      computerId,
      generation,
      name,
      commands,
      filePolicy,
      workspaces: workspaces.map(
        ({ continuity: _continuity, ...folder }) => folder,
      ),
    },
    step: settings.setup.computer,
    connector: settings.connectors.secureMcp,
    connect: settings.setup.connect,
  });
}

export function settingsCommand(change: SettingsChange): string {
  return JSON.stringify({
    kind: change.kind,
    now: change.now ?? "",
    input: change.input,
  });
}
