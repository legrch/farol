import type { ProductSettings } from "../../../src/pkg/product-settings/contract";

// The desktop's side of Go's settings and connector record rules: what it sends
// of the current document, the one change it asks for, and how the answered
// fields are written back into the document. It decides nothing. The Settings
// service validates the result and keeps the only writer.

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

type Fields = Record<string, unknown>;

// An absent field is unchanged and null clears it.
type Patch = Readonly<{
  revision?: number;
  generation?: number;
  name?: string;
  commands?: string;
  filePolicy?: string;
  added?: Fields;
  removed?: string;
  folders?: readonly (Fields & { workspaceId: string })[];
  step?: Fields;
  dropRuntime?: true;
  connector?: Fields;
  connect?: Fields;
}>;

// Fields the file leaves out instead of writing null.
const omitted = new Set([
  "gitMetadata",
  "chatgptApp",
  "appVerificationPending",
]);

function assign(into: Fields, changes: Fields): void {
  for (const [name, value] of Object.entries(changes))
    if (value === null && omitted.has(name)) delete into[name];
    else into[name] = value;
}

/** The document with Go's answer in it; the same object when nothing changes. */
export function withPatch(
  settings: ProductSettings,
  raw: string,
): ProductSettings {
  const patch = JSON.parse(raw) as Patch;
  if (Object.keys(patch).length === 0) return settings;
  const next = structuredClone(settings);
  const computer = next.computer as unknown as Fields;
  if (patch.revision !== undefined) next.revision = patch.revision;
  for (const name of ["generation", "name", "commands", "filePolicy"] as const)
    if (patch[name] !== undefined) computer[name] = patch[name];
  let workspaces = next.computer.workspaces as unknown as Fields[];
  if (patch.removed !== undefined)
    workspaces = workspaces.filter(
      (item) => item.workspaceId !== patch.removed,
    );
  if (patch.added !== undefined) {
    const { accessCheck, ...added } = patch.added;
    // A folder that was never checked has no check at all.
    workspaces = [
      ...workspaces,
      accessCheck === null ? added : { ...added, accessCheck },
    ];
  }
  for (const { workspaceId, ...changes } of patch.folders ?? []) {
    const folder = workspaces.find((item) => item.workspaceId === workspaceId)!;
    assign(folder, changes);
    // A folder that gains its identity saves its missing check as absent.
    if (changes.rootIdentity !== undefined) folder.accessCheck ??= null;
  }
  computer.workspaces = workspaces;
  assign(next.setup.computer as unknown as Fields, patch.step ?? {});
  const connector = next.connectors.secureMcp as unknown as Fields;
  assign(connector, patch.connector ?? {});
  if (patch.dropRuntime) connector.runtime = null;
  if (patch.connect !== undefined)
    next.setup.connect = patch.connect as ProductSettings["setup"]["connect"];
  return next;
}
