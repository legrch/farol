import { vi } from "vitest";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationSnapshot,
} from "../../apps/desktop/ipc/configuration/contract";
import { guidedSettingsFixture } from "../fixtures/guided-onboarding";
import { validate, type Json } from "../../apps/desktop/bridge/wire";
import { createDesktopAuthority } from "../../apps/desktop/host/computer/authority";
import {
  createFolderCommands,
  type FolderCommand,
} from "../../apps/desktop/configuration/computer/folder/commands";

// The desktop's side of the folder commands over a scripted link to Go and no
// real dialog. What Go judges is tested in Go; the whole path over a real core
// is in tests/integration.

const settings = guidedSettingsFixture();
export const workspaceId = settings.computer.workspaces[0]!.workspaceId;
export const root = settings.computer.workspaces[0]!.root;
export const operationId = "00000000-0000-4000-8000-0000000000aa";
const snapshot: ProductConfigurationSnapshot = { status: "ready", settings };

export type Reply = {
  status: "done" | "refused" | "unknown";
  code?: string;
  answer?: Record<string, unknown>;
  unrun?: true;
  gone?: true;
};

export const done = (answer: Record<string, unknown> = {}): Reply => ({
  status: "done",
  answer: { status: "done", ...answer },
});

export const mutation = {
  operationId,
  workspaceId,
  relativePath: "note.md",
  operation: "edit",
  bytes: "6",
  replacements: 1,
  beforeSHA256: "a".repeat(64),
  afterSHA256: "b".repeat(64),
  resultRetention: "durable",
  redelivered: false,
};

export const preview = {
  operationId,
  workspaceId,
  relativePath: "note.md",
  bytes: "7",
  beforeSHA256: "a".repeat(64),
  expiresAt: "2026-12-01T00:00:00.000Z",
};

export function fixture(replies: Record<string, Reply | Reply[]> = {}) {
  const state = {
    served: true,
    editing: false,
    fence: null as "AUTHORITY_CHANGE_IN_PROGRESS" | null,
    previewed: null as { operationId: string } | null,
    selected: "cancelled" as
      | "cancelled"
      | "invalid"
      | {
          root: string;
          label: string;
          rootIdentity: { device: string; inode: string };
        },
    file: { path: "/approved/note.md" } as
      { path: string } | "cancelled" | "invalid",
  };
  const asked: { name: string; body: Record<string, unknown> }[] = [];
  const log: string[] = [];
  const shapes: string[] = [];
  const waits: number[] = [];
  const link = {
    refresh: vi.fn(async () => {
      log.push("refresh");
    }),
    ask: vi.fn(
      async (
        method: string,
        body: Json,
        shape: Readonly<{ body: string; answer: string }>,
        call: Readonly<{ timeoutMs: number }>,
      ) => {
        waits.push(call.timeoutMs);
        const name = method.replace("computer.folder.", "");
        asked.push({ name, body: body as Record<string, unknown> });
        log.push(name);
        if (!validate(shape.body, body)) shapes.push(name);
        const reply = replies[name];
        return (
          (Array.isArray(reply) ? reply.shift() : reply) ?? {
            status: "done" as const,
            answer: { status: "done" },
          }
        );
      },
    ),
  };
  const pickedWorkspaceFile = vi.fn(async () => state.file);
  const selectedWorkspace = vi.fn(async () => state.selected);
  const authority = createDesktopAuthority({
    link: () => (state.served ? (link as never) : null),
    facts: { changed: async () => true },
    warn: () => undefined,
  });
  const commands = createFolderCommands({
    configuration: () => ({ snapshot: () => snapshot }),
    // As the product's: a code outside the closed set of results throws.
    configurationFailure: (error) =>
      ProductConfigurationResultSchema.parse({ ok: false, error, snapshot }),
    folderLink: () => (state.served ? (link as never) : null),
    // A change of the authority is one call of its own; see host/computer/authority.
    authority: {
      guide: authority.guide,
      change: async (command, effect) => {
        if (!state.served)
          return { status: "refused", code: "SETTINGS_UNAVAILABLE" };
        asked.push({ name: command.kind, body: { ...effect } });
        return (replies.change ?? { status: "done", answer: {} }) as never;
      },
    },
    desktopAdmission: {
      occupied: (kind) => kind === "workspace-mutation" && state.editing,
      reserveAdmitted: (kind) => {
        log.push(`reserve:${kind}`);
        state.editing = true;
        return {
          refusal: async () => state.fence,
          release: () => {
            log.push("release");
            state.editing = false;
          },
        };
      },
    },
    selectedWorkspace,
    pickedWorkspaceFile,
    getPreviewedEdit: () => state.previewed,
    setPreviewedEdit: (value) => {
      state.previewed = value;
    },
  });
  return {
    state,
    authority,
    asked,
    log,
    link,
    // Names of requests the wire would not carry.
    shapes,
    waits,
    selectedWorkspace,
    pickedWorkspaceFile,
    commands,
    run: (command: FolderCommand) => commands.configureAdmittedFolder(command),
  };
}

export const apply: FolderCommand = {
  kind: "computer.apply-workspace-edit",
  operationId,
  oldText: "before",
  newText: "after",
};

const everyName = [
  "change",
  "discard",
  "pick",
  "list",
  "search",
  "prepare",
  "preview",
  "apply",
  "observe",
  "acknowledge",
  "cancel",
];

export const every = (reply: Reply) =>
  Object.fromEntries(everyName.map((name) => [name, reply]));
