import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
  type WorkspaceRootIdentity,
} from "../../../src/pkg/product-settings/contract";
import type {
  CallLoss,
  OwnerAnswer,
  SettingsDocuments,
} from "../bridge/settings";
import type {
  ComputerAuthorityChanged,
  FolderFacts,
  FolderListAnswer,
  FolderMutation,
  FolderMutationAnswer,
  FolderPickAnswer,
  FolderPicked,
  FolderPreview,
  FolderPreviewAnswer,
  FolderSearchAnswer,
  FolderWithdrawAnswer,
  Json,
} from "../bridge/wire";
import type { SecureMcpConnectorRuntime } from "../connector/remote";
import type { DesktopAdmission } from "../host/admission";
import type { AuthorityEffect, DesktopAuthority } from "../host/authority";
import { authorityFailure } from "./authority";
import type { ProductConfigurationService } from "./product";

// The desktop's side of the folder commands. Go alone judges and records them;
// this opens the native pickers, passes what only the desktop knows, keeps its
// reservation around an edit and shows the answer. A command is asked once and
// never again.

export type FolderCommand = Extract<
  ProductConfigurationCommand,
  {
    kind:
      | "computer.choose-workspace"
      | "computer.add-workspace"
      | "computer.check-folder"
      | "computer.verify-workspace"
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

/** The preview Go keeps, as far as an update's admission needs to know it. */
export type PreviewedEdit = Readonly<{ operationId: string }>;

/** The one channel to Go's owners over the settings document. */
export type FolderLink = Pick<SettingsDocuments, "ask">;

export type FolderFactPorts = Readonly<{
  codexAgentOperationActive: () => boolean;
  desktopAdmission: Pick<DesktopAdmission, "occupied" | "closed">;
  secureMcpConnectorRuntime: () => Pick<
    SecureMcpConnectorRuntime,
    "isRunning"
  > | null;
}>;

/** What only the desktop knows, measured for one call. */
export function folderFacts(ports: FolderFactPorts): FolderFacts {
  return {
    agent: ports.codexAgentOperationActive(),
    connecting:
      ports.desktopAdmission.occupied("connector-task") ||
      ports.secureMcpConnectorRuntime()?.isRunning() === true,
    closed: ports.desktopAdmission.closed(),
    editing: ports.desktopAdmission.occupied("workspace-mutation"),
  };
}

export type FolderCommandPorts = FolderFactPorts &
  Readonly<{
    configuration: () => Pick<ProductConfigurationService, "snapshot"> | null;
    configurationFailure: (error: Refused) => ProductConfigurationResult;
    folderLink: () => FolderLink | null;
    authority: Pick<DesktopAuthority, "change">;
    desktopAdmission: Pick<
      DesktopAdmission,
      "occupied" | "closed" | "reserveAdmitted"
    >;
    runtime: () => { identity: string | null } | null;
    selectedWorkspace: () => Promise<
      SelectedWorkspace | "cancelled" | "invalid"
    >;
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
  saved: "SETTINGS_WRITE_FAILED",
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
// A launch check that never reached the core did nothing and is asked again.
const withdrawalTries = 5;
const withdrawalPauseMs = 100;

export type FolderName =
  | "discard"
  | "pick"
  | "check"
  | "withdraw"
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
  discard: { body: "FolderRequest", answer: "FolderAnswer" },
  pick: { body: "FolderPickRequest", answer: "FolderPickAnswer" },
  check: { body: "FolderCheckRequest", answer: "FolderAnswer" },
  withdraw: { body: "FolderRequest", answer: "FolderWithdrawAnswer" },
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

export type FolderWithdrawal = Asked<FolderWithdrawAnswer>;

/** The launch check of the saved folders. */
export async function askFolderWithdrawal(
  folderLink: () => FolderLink | null,
  facts: () => FolderFacts,
): Promise<FolderWithdrawal> {
  for (let tries = 1; ; tries += 1) {
    const link = folderLink();
    const reply: FolderWithdrawal = link
      ? await askFolder<FolderWithdrawAnswer>(
          link,
          "withdraw",
          { facts: facts() },
          recordMillis,
        )
      : noCore;
    if (!reply.unrun || tries === withdrawalTries) return reply;
    await new Promise<void>((resolve) =>
      setTimeout(resolve, withdrawalPauseMs),
    );
  }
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
  const facts = () => folderFacts(ports);

  function ok(evidence?: Evidence): ProductConfigurationResult {
    return ProductConfigurationResultSchema.parse({
      ok: true,
      snapshot: ports.configuration()!.snapshot(),
      ...(evidence === undefined ? {} : { evidence }),
    });
  }

  // A code the window does not know reads as the ordinary settings failure.
  function failed(
    reply: Readonly<{ status: string; code?: string }>,
    lostAs: Refused,
  ): ProductConfigurationResult {
    if (reply.code !== undefined) {
      try {
        return ports.configurationFailure(reply.code as Refused);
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
    | { answer: A; failure?: undefined }
    | { failure: ProductConfigurationResult; reply?: Asked<A> }
  > {
    const link = ports.folderLink();
    const reply: Asked<A> = link
      ? await askFolder<A>(link, name, body, timeoutMs)
      : noCore;
    if (reply.status === "done" && reply.code === undefined && reply.answer)
      return { answer: reply.answer };
    return { failure: failed(reply, lostAs), reply };
  }

  // One of the two commands that change the authority. An answer of done with a
  // code says what of it could not be recorded.
  async function change(
    command: Extract<
      FolderCommand,
      { kind: "computer.add-workspace" | "computer.verify-workspace" }
    >,
    effect: AuthorityEffect,
  ): Promise<
    | { answer: ComputerAuthorityChanged; failure?: undefined }
    | {
        failure: ProductConfigurationResult;
        answer?: ComputerAuthorityChanged | undefined;
      }
  > {
    const reply = await ports.authority.change(command, effect);
    if (reply.status === "done" && reply.code === undefined && reply.answer)
      return { answer: reply.answer };
    return {
      failure: ports.configurationFailure(authorityFailure(reply)),
      answer: reply.answer,
    };
  }

  function forget(operationId: string): void {
    if (ports.getPreviewedEdit()?.operationId === operationId)
      ports.setPreviewedEdit(null);
  }

  async function choose(): Promise<ProductConfigurationResult> {
    const dropped = await ask("discard", { facts: facts() }, lost.held);
    if (dropped.failure) return dropped.failure;
    const selected = await ports.selectedWorkspace();
    const kept = await ask<FolderPickAnswer>(
      "pick",
      { facts: facts(), picked: picked(selected) },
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
      // No picker is opened for an add that would be refused.
      if (ports.codexAgentOperationActive())
        return ports.configurationFailure("CODEX_HOST_TASK_IN_PROGRESS");
      chosen = picked(await ports.selectedWorkspace());
    }
    const added = await change(command, {
      add: {
        ...(chosen
          ? { picked: chosen }
          : { selectionId: command.selectionId! }),
        ...(command.access === undefined ? {} : { access: command.access }),
      },
    });
    if (added.failure) return added.failure;
    return ok({
      kind: "computer.workspace-selection",
      workspaceId: added.answer.workspaceId!,
    });
  }

  async function verify(
    command: Extract<FolderCommand, { kind: "computer.verify-workspace" }>,
  ): Promise<ProductConfigurationResult> {
    // Farol's own check of a saved mark is Go's to ask, under what it saved.
    if (command.confirms !== undefined)
      return ports.configurationFailure("SETTINGS_INPUT_INVALID");
    const identity = ports.runtime()?.identity;
    const verified = await change(command, {
      verify: {
        workspaceId: command.workspaceId,
        ...(command.checkId === undefined ? {} : { checkId: command.checkId }),
        ...(command.expectedRevision === undefined
          ? {}
          : { expectedRevision: String(command.expectedRevision) }),
        ...(identity ? { runtime: identity } : {}),
      },
    });
    // Diagnostic only: the folder at the path is the folder.
    const drift = verified.answer?.drift;
    if (drift === "device-renumbered" || drift === "different-object")
      console.warn(
        `FAROL_WORKSPACE_ROOT_OBSERVED:${JSON.stringify({ drift })}`,
      );
    if (verified.failure) return verified.failure;
    return ok({
      kind: "computer.workspace-inspection",
      workspaceId: command.workspaceId,
      relativePath: ".",
      ...(verified.answer.writableByOthers
        ? { writableByOthers: true as const }
        : {}),
    });
  }

  async function prepare(
    workspaceId: string,
  ): Promise<ProductConfigurationResult> {
    const prepared = await ask<FolderPreviewAnswer>(
      "prepare",
      { facts: facts(), workspaceId },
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
    // Measured before this call reserves, so Go sees only another one's edit.
    const known = facts();
    const reservation = known.editing
      ? null
      : ports.desktopAdmission.reserveAdmitted("workspace-mutation");
    let applied;
    try {
      // The edit did not run, so its preview stays.
      const refused = await reservation?.refusal();
      if (refused) return ports.configurationFailure(refused);
      applied = await ask<FolderMutationAnswer>(
        "apply",
        {
          facts: known,
          operationId: command.operationId,
          oldText: command.oldText,
          newText: command.newText,
          deadlineMillis: String(Date.now() + editMillis - 1000),
        },
        lost.edit,
        recordMillis,
      );
    } finally {
      reservation?.release();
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
      case "computer.check-folder": {
        const checked = await ask(
          "check",
          {
            workspaceId: command.workspaceId,
            ...(command.checkId === undefined
              ? {}
              : { checkId: command.checkId }),
          },
          lost.saved,
          recordMillis,
        );
        return checked.failure ?? ok();
      }
      case "computer.verify-workspace":
        return verify(command);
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
            facts: facts(),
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
            facts: facts(),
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
        // Go holds a preview in its process only: one it does not know, or of a
        // core that is gone, must not hold an update back.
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
