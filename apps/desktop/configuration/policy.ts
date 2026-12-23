import { z } from "zod";
import { BridgeError } from "../bridge/client";
import { SecureMcpConnectorSchema } from "../../../src/pkg/product-settings/connector";
import {
  ProductSettingsSchema,
  type ProductSettings,
} from "../../../src/pkg/product-settings/contract";
import { SetupReadinessSchema } from "../../../src/pkg/product-settings/setup";
import { ApprovedProductWorkspaceSchema } from "../../../src/pkg/product-settings/workspace";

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

type Fields = Record<string, unknown>;

const computer = ProductSettingsSchema.shape.computer.shape;
const folder = ApprovedProductWorkspaceSchema.shape;
const record = SecureMcpConnectorSchema.shape;

const added = z.strictObject({
  workspaceId: folder.workspaceId,
  root: folder.root,
  label: folder.label,
  access: folder.access,
  excludedPaths: folder.excludedPaths,
  rootIdentity: folder.rootIdentity,
  gitMetadata: folder.gitMetadata,
  gitHistoryApproved: folder.gitHistoryApproved,
  accessCheck: folder.accessCheck,
});

const changedFolder = z.strictObject({
  workspaceId: folder.workspaceId,
  access: folder.access.optional(),
  excludedPaths: folder.excludedPaths.optional(),
  gitHistoryApproved: folder.gitHistoryApproved,
  rootIdentity: folder.rootIdentity,
  gitMetadata: folder.gitMetadata.unwrap().nullable().optional(),
  accessCheck: folder.accessCheck,
});

// The one shape Go may answer with. An absent field is unchanged and null
// clears it; anything else is no answer at all.
export const SettingsPatchSchema = z.strictObject({
  revision: z.number().int().positive().optional(),
  generation: computer.generation.optional(),
  name: computer.name.optional(),
  commands: computer.commands.removeDefault().optional(),
  filePolicy: computer.filePolicy,
  added: added.optional(),
  removed: folder.workspaceId.optional(),
  folders: z.array(changedFolder).optional(),
  step: SetupReadinessSchema.pick({
    configured: true,
    reachable: true,
    outcomeUnknown: true,
    verified: true,
    needsAction: true,
    unavailable: true,
  })
    .partial()
    .optional(),
  dropRuntime: z.literal(true).optional(),
  connector: z
    .strictObject({
      generation: record.generation.optional(),
      tunnelId: record.tunnelId.optional(),
      tunnelClient: record.tunnelClient.optional(),
      credential: record.credential.optional(),
      chatgptApp: record.chatgptApp,
      appVerificationPending: z.boolean().nullable().optional(),
      runtime: record.runtime.optional(),
      challenge: record.challenge.removeDefault().optional(),
      attachment: record.attachment.optional(),
      lastVerifiedAttachment: record.lastVerifiedAttachment
        .removeDefault()
        .optional(),
    })
    .optional(),
  connect: SetupReadinessSchema.optional(),
});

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

/**
 * The document with Go's answer in it; the same object when nothing changes. It
 * throws on an answer outside the closed shape, for a folder the document does
 * not hold, or with a revision that is neither this one nor the next.
 */
export function withPatch(
  settings: ProductSettings,
  raw: string,
): ProductSettings {
  const patch = SettingsPatchSchema.parse(JSON.parse(raw));
  if (
    patch.revision !== undefined &&
    patch.revision !== settings.revision &&
    patch.revision !== settings.revision + 1
  )
    throw new Error("the answer is for another revision");
  const held = (id: string) => {
    const found = settings.computer.workspaces.some(
      (item) => item.workspaceId === id,
    );
    if (!found) throw new Error("the answer names an absent folder");
  };
  if (patch.removed !== undefined) held(patch.removed);
  patch.folders?.forEach((item) => held(item.workspaceId));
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
    const { accessCheck, ...added } = patch.added as Fields;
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
