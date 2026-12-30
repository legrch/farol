import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
  type WorkspaceRootIdentity,
} from "../../ipc/configuration/contract";
import { GuideScopeSchema } from "../../ipc/configuration/command";
import { type followGuide, readGuide } from "../../bridge/computer/guide";
import type {
  CallLoss,
  OwnerAnswer,
  SettingsDocuments,
} from "../../bridge/computer/settings";
import type {
  FolderListAnswer,
  FolderMutation,
  FolderMutationAnswer,
  FolderPickAnswer,
  FolderPicked,
  FolderPreview,
  FolderPreviewAnswer,
  FolderSearchAnswer,
  Json,
} from "../../bridge/wire";
import type { DesktopAdmission } from "../../host/admission";
import type { DesktopAuthority } from "../../host/computer/authority";
import { notSaved } from "../../connector/unrecorded";
import { authorityFailure, caveatOf } from "./authority";
import type { ProductConfigurationService } from "../product";

// The desktop's side of the folder commands. Go alone judges and records them;
// this opens the native pickers, holds one edit at a time and shows the answer. A command is asked once and
// never again.

export type FolderCommand = Extract<
  ProductConfigurationCommand,
  {
    kind:
      | "computer.choose-workspace"
      | "computer.add-workspace"
      | "computer.guide-folder"
      | "computer.list-workspace"
      | "computer.search-workspace"
      | "computer.prepare-workspace-edit"
      | "computer.apply-workspace-edit"
      | "computer.observe-workspace-edit"
      | "computer.ack-workspace-edit"
      | "computer.cancel-workspace-edit";
  }
>;

export type SelectedWorkspace = Readonly<{
  root: string;
  label: string;
  rootIdentity: WorkspaceRootIdentity;
}>;

export type PreviewedEdit = Readonly<{ operationId: string }>;

/** The one channel to Go's owners over the settings document. */
export type FolderLink = Pick<SettingsDocuments, "ask" | "refresh">;

export type FolderCommandPorts = Readonly<{
  configuration: () => Pick<ProductConfigurationService, "snapshot"> | null;
  configurationFailure: (error: Refused) => ProductConfigurationResult;
  folderLink: () => FolderLink | null;
  authority: Pick<DesktopAuthority, "change" | "guide">;
  desktopAdmission: Pick<DesktopAdmission, "occupied" | "reserveAdmitted">;
  selectedWorkspace: () => Promise<SelectedWorkspace | "cancelled" | "invalid">;
  pickedWorkspaceFile: (
    root: string,
    labels: Readonly<{ title: string; buttonLabel: string }>,
  ) => Promise<Readonly<{ path: string }> | "cancelled" | "invalid">;
  getPreviewedEdit: () => PreviewedEdit | null;
  setPreviewedEdit: (value: PreviewedEdit | null) => void;
}>;

type Refused = Extract<ProductConfigurationResult, { ok: false }>["error"];
type Evidence = Extract<ProductConfigurationResult, { ok: true }>["evidence"];

// What a command says where its answer is lost: it may have happened. A pick and
// a preview save nothing.
const lost = {
  read: "WORKSPACE_READ_FAILED",
  edit: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  held: "SETTINGS_UNAVAILABLE",
} as const satisfies Record<string, Refused>;

// The core bounds an edit and its outcome by the deadline given, so the wait
// here ends after it. An edit itself is waited for as a record: its hold and
// its record end after that deadline.
const editMillis = 15_000;
const readMillis = 16_000;
// A verification binds, inspects and records.
const recordMillis = 30_000;

export type FolderName =
  | "discard"
  | "pick"
  | "check"
  | "list"
  | "search"
  | "prepare"
  | "preview"
  | "cancel"
  | "apply"
  | "observe"
  | "acknowledge";

// The wire shapes of one method.
const shapes: Readonly<
  Record<FolderName, Readonly<{ body: string; answer: string }>>
> = {
  discard: { body: "Empty", answer: "FolderAnswer" },
  pick: { body: "FolderPickRequest", answer: "FolderPickAnswer" },
  check: { body: "FolderCheckRequest", answer: "FolderAnswer" },
  list: { body: "FolderListRequest", answer: "FolderListAnswer" },
  search: { body: "FolderSearchRequest", answer: "FolderSearchAnswer" },
  prepare: { body: "FolderPrepareRequest", answer: "FolderPreviewAnswer" },
  preview: { body: "FolderPreviewRequest", answer: "FolderPreviewAnswer" },
  cancel: { body: "FolderCancelRequest", answer: "FolderAnswer" },
  apply: { body: "FolderApplyRequest", answer: "FolderMutationAnswer" },
  observe: { body: "FolderResultRequest", answer: "FolderMutationAnswer" },
  acknowledge: { body: "FolderResultRequest", answer: "FolderAnswer" },
};

export type Asked<A extends OwnerAnswer> = CallLoss &
  Readonly<{
    status: "done" | "refused" | "unknown";
    code?: string;
    answer?: A;
  }>;

const noCore = {
  status: "refused",
  code: "SETTINGS_UNAVAILABLE",
  unrun: true,
  gone: true,
} as const;

/** One method of the folder owner over the given link. */
export function askFolder<A extends OwnerAnswer>(
  link: FolderLink,
  name: FolderName,
  body: object,
  timeoutMs: number,
): Promise<Asked<A>> {
  return link.ask<A>(`computer.folder.${name}`, body as Json, shapes[name], {
    effect: name !== "list" && name !== "search",
    timeoutMs,
  }) as Promise<Asked<A>>;
}

const picked = (
  selected: SelectedWorkspace | "cancelled" | "invalid",
): FolderPicked =>
  typeof selected === "string"
    ? { answer: selected }
    : {
        answer: "chosen",
        root: selected.root,
        label: selected.label,
        identity: selected.rootIdentity,
      };

function preview(found: FolderPreview): Evidence {
  return {
    kind: "computer.workspace-edit-preview",
    operationId: found.operationId,
    workspaceId: found.workspaceId,
    relativePath: found.relativePath,
    bytes: Number(found.bytes),
    beforeSha256: found.beforeSHA256,
    expiresAt: found.expiresAt,
  };
}

function mutation(found: FolderMutation): Evidence {
  return {
    kind: "computer.workspace-mutation",
    operationId: found.operationId,
    workspaceId: found.workspaceId,
    relativePath: found.relativePath,
    operation: found.operation,
    bytes: Number(found.bytes),
    replacements: found.replacements,
    ...(found.beforeSHA256 === undefined
      ? {}
      : { beforeSha256: found.beforeSHA256 }),
    afterSha256: found.afterSHA256,
    resultRetention: found.resultRetention,
    redelivered: found.redelivered,
  } as Evidence;
}

export function createFolderCommands(ports: FolderCommandPorts) {
  // The guides sent for Full, so that a later observation reads as the first
  // answer does.
  const fullGuides = new Set<string>();

  function ok(
    evidence?: Evidence,
    caveat?: ReturnType<typeof caveatOf>,
  ): ProductConfigurationResult {
    return ProductConfigurationResultSchema.parse({
      ok: true,
      snapshot: ports.configuration()!.snapshot(),
      ...(evidence === undefined ? {} : { evidence }),
      ...(caveat ? { caveat } : {}),
    });
  }

  // Done: whole, or with a caveat which the result carries to the window.
  function done(
    reply: Readonly<{ status: string; code?: string | undefined }>,
  ): boolean {
    return (
      reply.status === "done" &&
      (reply.code === undefined || caveatOf(reply.code) !== undefined)
    );
  }

  // A code the window does not know reads as the ordinary settings failure.
  function failed(
    reply: Readonly<{ status: string; code?: string }>,
    lostAs: Refused,
  ): ProductConfigurationResult {
    if (reply.code !== undefined) {
      try {
        const code = reply.code as Refused;
        return ports.configurationFailure(
          reply.status === "refused" ? notSaved(code) : code,
        );
      } catch {
        // Not one of the codes of a result.
      }
    }
    return ports.configurationFailure(
      reply.status === "refused" ? "SETTINGS_UNAVAILABLE" : lostAs,
    );
  }

  // The answer of one command, or the result that says why there is none.
  async function ask<A extends OwnerAnswer>(
    name: FolderName,
    body: object,
    lostAs: Refused,
    timeoutMs: number = readMillis,
  ): Promise<
    | { answer: A; caveat: ReturnType<typeof caveatOf>; failure?: undefined }
    | { failure: ProductConfigurationResult; reply?: Asked<A> }
  > {
    const link = ports.folderLink();
    const reply: Asked<A> = link
      ? await askFolder<A>(link, name, body, timeoutMs)
      : noCore;
    if (done(reply) && reply.answer)
      return { answer: reply.answer, caveat: caveatOf(reply.code) };
    return { failure: failed(reply, lostAs), reply };
  }

  function forget(operationId: string): void {
    if (ports.getPreviewedEdit()?.operationId === operationId)
      ports.setPreviewedEdit(null);
  }

  async function choose(): Promise<ProductConfigurationResult> {
    const dropped = await ask("discard", {}, lost.held);
    if (dropped.failure) return dropped.failure;
    const selected = await ports.selectedWorkspace();
    const kept = await ask<FolderPickAnswer>(
      "pick",
      { picked: picked(selected) },
      lost.held,
    );
    if (kept.failure) return kept.failure;
    return ok({
      kind: "computer.workspace-pick",
      selectionId: kept.answer.selectionId!,
      displayPath: kept.answer.displayPath!,
    });
  }

  async function add(
    command: Extract<FolderCommand, { kind: "computer.add-workspace" }>,
  ): Promise<ProductConfigurationResult> {
    let chosen: FolderPicked | undefined;
    if (command.selectionId === undefined) {
      chosen = picked(await ports.selectedWorkspace());
    }
    const added = await ports.authority.change(command, {
      add: {
        ...(chosen
          ? { picked: chosen }
          : { selectionId: command.selectionId! }),
        ...(command.access === undefined ? {} : { access: command.access }),
      },
    });
    if (!done(added) || !added.answer)
      return ports.configurationFailure(authorityFailure(added));
    const revision = Number(added.answer.revision);
    if (
      !added.answer.workspaceId ||
      !Number.isSafeInteger(revision) ||
      revision <= 0
    )
      return ports.configurationFailure("SETTINGS_WRITE_FAILED");
    return ok(
      {
        kind: "computer.workspace-selection",
        workspaceId: added.answer.workspaceId,
        revision,
      },
      caveatOf(added.code),
    );
  }

  async function guide(
    command: Extract<FolderCommand, { kind: "computer.guide-folder" }>,
  ): Promise<ProductConfigurationResult> {
    const link = ports.folderLink();
    if (!link) return ports.configurationFailure("SETTINGS_UNAVAILABLE");
    if (command.observe) {
      const answered = ports.authority.guide.observe(link, command.operationId);
      const reply = await readGuide(link, command.operationId, answered);
      if (reply.answer) answered(reply.answer);
      if (
        reply.status !== "done" ||
        !reply.answer ||
        reply.answer.operationId !== command.operationId ||
        reply.answer.state === "running"
      )
        return ports.configurationFailure("SETTINGS_UNAVAILABLE");
      return progressOf(reply);
    }
    const { generation, connectorGeneration, folderIds, buildId, credential } =
      GuideScopeSchema.parse(command);
    if (command.commands === "full") fullGuides.add(command.operationId);
    return progressOf(
      await ports.authority.guide.submit({
        operationId: command.operationId,
        workspaceId: command.workspaceId,
        folderIds,
        buildId,
        credential,
        ...(command.continues === undefined
          ? {}
          : { continues: command.continues }),
        ...(command.previousRuntime === undefined
          ? {}
          : { previousRuntime: command.previousRuntime }),
        ...(command.access === undefined ? {} : { access: command.access }),
        ...(command.commands === undefined
          ? {}
          : { commands: command.commands }),
        ...(command.commandGeneration === undefined
          ? {}
          : { commandGeneration: String(command.commandGeneration) }),
        ...(command.previousCommands === undefined
          ? {}
          : { previousCommands: command.previousCommands }),
        ...(command.filePolicy === undefined
          ? {}
          : { filePolicy: command.filePolicy }),
        ...(command.gitHistoryApproved === undefined
          ? {}
          : { gitHistoryApproved: command.gitHistoryApproved }),
        ...(command.tunnelId === undefined
          ? {}
          : { tunnelId: command.tunnelId }),
        ...(command.executableSha256 === undefined
          ? {}
          : { executableSha256: command.executableSha256 }),
        ...(command.selectedApp === undefined
          ? {}
          : { selectedApp: command.selectedApp }),
        generation: String(generation),
        connectorGeneration: String(connectorGeneration),
      }),
    );
  }

  function progressOf({
    status,
    code,
    answer,
  }: Awaited<ReturnType<typeof followGuide>>): ProductConfigurationResult {
    const reason = code === undefined ? {} : { code };
    if (!answer)
      return ports.configurationFailure(
        authorityFailure({ status, ...reason }),
      );
    const { state, operationId, step, workspaceId, reconnected, leftStopped } =
      answer;
    const progress = {
      operationId,
      state,
      ...(step === undefined ? {} : { step }),
      ...reason,
      ...(workspaceId === undefined ? {} : { workspaceId }),
      reconnected,
      leftStopped,
    };
    if (state === "done")
      return ProductConfigurationResultSchema.parse({
        ok: true,
        snapshot: ports.configuration()!.snapshot(),
        guide: progress,
      });
    const known = ProductConfigurationResultSchema.options[1].shape.error;
    // Go restores only after the write of Full is confirmed. With Full, an end
    // at one of these steps therefore means that the access is saved, and it
    // is never said to be unchanged.
    const saved =
      fullGuides.has(operationId) &&
      (step === "verify" || step === "check" || step === "start");
    const error = saved
      ? "SETTINGS_SAVED_NOT_RESTORED"
      : state === "changed" || state === "busy"
        ? (known.safeParse(code).data ?? "SETTINGS_UNAVAILABLE")
        : authorityFailure({
            status:
              state === "unknown"
                ? "unknown"
                : state === "failed" && (step === "verify" || step === "check")
                  ? "done"
                  : "refused",
            ...reason,
          });
    return ProductConfigurationResultSchema.parse({
      ...ports.configurationFailure(error),
      guide: progress,
    });
  }

  async function prepare(
    workspaceId: string,
  ): Promise<ProductConfigurationResult> {
    const prepared = await ask<FolderPreviewAnswer>(
      "prepare",
      { workspaceId },
      lost.held,
    );
    if (prepared.failure) return prepared.failure;
    let found = prepared.answer.preview;
    if (!found) {
      // Go keeps no preview now.
      ports.setPreviewedEdit(null);
      const snapshot = ports.configuration()!.snapshot();
      const root =
        snapshot.status === "ready"
          ? snapshot.settings.computer.workspaces.find(
              (folder) => folder.workspaceId === workspaceId,
            )?.root
          : undefined;
      if (root === undefined)
        return ports.configurationFailure("WORKSPACE_NOT_FOUND");
      const file = await ports.pickedWorkspaceFile(root, {
        title: "Choose a text file for a guarded edit",
        buttonLabel: "Review Edit",
      });
      const read = await ask<FolderPreviewAnswer>(
        "preview",
        {
          workspaceId,
          ...(typeof file === "string"
            ? { answer: file }
            : { answer: "chosen", path: file.path }),
        },
        lost.read,
      );
      if (read.failure) return read.failure;
      found = read.answer.preview!;
    }
    ports.setPreviewedEdit({ operationId: found.operationId });
    return ok(preview(found));
  }

  async function apply(
    command: Extract<FolderCommand, { kind: "computer.apply-workspace-edit" }>,
  ): Promise<ProductConfigurationResult> {
    // One edit of this window at a time; its preview stays.
    if (ports.desktopAdmission.occupied("workspace-mutation"))
      return ports.configurationFailure("WORKSPACE_MUTATION_IN_PROGRESS");
    const reservation =
      ports.desktopAdmission.reserveAdmitted("workspace-mutation");
    let applied;
    try {
      // The edit did not run, so its preview stays.
      const refused = await reservation.refusal();
      if (refused) return ports.configurationFailure(refused);
      applied = await ask<FolderMutationAnswer>(
        "apply",
        {
          operationId: command.operationId,
          oldText: command.oldText,
          newText: command.newText,
          deadlineMillis: String(Date.now() + editMillis - 1000),
        },
        lost.edit,
        recordMillis,
      );
    } finally {
      reservation.release();
    }
    // Go drops the preview it was asked for, but for one asked during an edit;
    // a call that never reached it dropped none.
    const kept =
      applied.failure !== undefined &&
      (applied.reply?.unrun === true ||
        (applied.reply?.code === "WORKSPACE_MUTATION_IN_PROGRESS" &&
          applied.reply.status === "refused"));
    if (!kept) forget(command.operationId);
    if (applied.failure) return applied.failure;
    return ok(mutation(applied.answer.mutation!));
  }

  async function configureAdmittedFolder(
    command: FolderCommand,
  ): Promise<ProductConfigurationResult> {
    switch (command.kind) {
      case "computer.choose-workspace":
        return choose();
      case "computer.add-workspace":
        return add(command);
      case "computer.guide-folder":
        return guide(command);
      case "computer.list-workspace": {
        const listed = await ask<FolderListAnswer>(
          "list",
          {
            workspaceId: command.workspaceId,
            relativePath: command.relativePath,
          },
          lost.read,
        );
        if (listed.failure) return listed.failure;
        return ok({
          kind: "computer.workspace-list",
          workspaceId: command.workspaceId,
          relativePath: command.relativePath,
          entries: listed.answer.entries as string[],
          truncated: listed.answer.truncated,
        });
      }
      case "computer.search-workspace": {
        try {
          const found = await ask<FolderSearchAnswer>(
            "search",
            {
              workspaceId: command.workspaceId,
              relativePath: command.relativePath,
              pattern: command.pattern,
            },
            lost.read,
          );
          if (found.failure) return found.failure;
          return ok({
            kind: "computer.workspace-search",
            workspaceId: command.workspaceId,
            relativePath: command.relativePath,
            pattern: command.pattern,
            matches: found.answer.matches.map((match) => ({
              ...match,
              line: Number(match.line),
            })),
            resultLimited: found.answer.resultLimited,
            scanLimited: found.answer.scanLimited,
          });
        } catch {
          // An answer the window cannot show is a failed read.
          return ports.configurationFailure(lost.read);
        }
      }
      case "computer.prepare-workspace-edit":
        return prepare(command.workspaceId);
      case "computer.apply-workspace-edit":
        return apply(command);
      case "computer.observe-workspace-edit": {
        const observed = await ask<FolderMutationAnswer>(
          "observe",
          {
            operationId: command.operationId,
            deadlineMillis: String(Date.now() + editMillis - 1000),
          },
          lost.edit,
          editMillis,
        );
        return observed.failure ?? ok(mutation(observed.answer.mutation!));
      }
      case "computer.ack-workspace-edit": {
        const acknowledged = await ask(
          "acknowledge",
          {
            operationId: command.operationId,
            deadlineMillis: String(Date.now() + editMillis - 1000),
          },
          lost.edit,
          editMillis,
        );
        return acknowledged.failure ?? ok();
      }
      case "computer.cancel-workspace-edit": {
        const cancelled = await ask(
          "cancel",
          { operationId: command.operationId },
          lost.held,
        );
        if (
          !cancelled.failure ||
          cancelled.reply?.gone ||
          cancelled.reply?.code === "WORKSPACE_MUTATION_PREVIEW_NOT_FOUND"
        )
          forget(command.operationId);
        return cancelled.failure ?? ok();
      }
    }
  }

  return Object.freeze({ configureAdmittedFolder });
}
