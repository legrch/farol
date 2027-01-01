import type { DesktopAdmission } from "../../../host/admission";
import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
} from "../../../ipc/configuration/contract";
import type {
  FolderMutationAnswer,
  FolderPreviewAnswer,
} from "../../../bridge/wire";
import {
  editMillis,
  lost,
  recordMillis,
  type FolderResults,
  type LinkPorts,
} from "./link";
import { preview, mutation } from "./evidence";

export type PreviewedEdit = Readonly<{ operationId: string }>;

export function createEdit(
  ports: Pick<LinkPorts, "configuration" | "configurationFailure"> &
    Readonly<{
      desktopAdmission: Pick<DesktopAdmission, "occupied" | "reserveAdmitted">;
      pickedWorkspaceFile: (
        root: string,
        labels: Readonly<{ title: string; buttonLabel: string }>,
      ) => Promise<Readonly<{ path: string }> | "cancelled" | "invalid">;
      getPreviewedEdit: () => PreviewedEdit | null;
      setPreviewedEdit: (value: PreviewedEdit | null) => void;
    }>,
  link: Pick<FolderResults, "ask" | "ok">,
) {
  const { ask, ok } = link;

  function editResult(
    reply: Awaited<ReturnType<typeof ask<FolderMutationAnswer>>>,
  ): ProductConfigurationResult {
    const answer = reply.failure ? reply.reply?.answer : reply.answer;
    const result = reply.failure ?? ok(mutation(reply.answer.mutation!));
    return answer?.offered === undefined
      ? result
      : { ...result, offered: answer.offered };
  }

  function forget(operationId: string): void {
    if (ports.getPreviewedEdit()?.operationId === operationId)
      ports.setPreviewedEdit(null);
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
    command: Extract<
      ProductConfigurationCommand,
      { kind: "computer.apply-workspace-edit" }
    >,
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
    return editResult(applied);
  }

  async function edit(
    command: Extract<
      ProductConfigurationCommand,
      {
        kind:
          | "computer.prepare-workspace-edit"
          | "computer.apply-workspace-edit"
          | "computer.observe-workspace-edit"
          | "computer.ack-workspace-edit"
          | "computer.cancel-workspace-edit";
      }
    >,
  ): Promise<ProductConfigurationResult> {
    switch (command.kind) {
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
        return editResult(observed);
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

  return edit;
}
