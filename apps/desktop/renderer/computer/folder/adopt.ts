// What the commands of a folder prepare and adopt: the check a later read may
// confirm, and the one Apply, observation and delivery of a guarded edit.
import type { ProductConfigurationEvidence } from "../../../../../src/pkg/product-settings/contract";
import { workspaceEditToAcknowledge } from "../../../../../src/ui/delivery";
import type {
  Intent,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
import {
  workspaceReadbackBinding,
  type WorkspaceReadbackBinding,
} from "../../../../../src/ui/workspace";
import type { Change } from "../../kit/change";
import { refused, unknown } from "../../kit/intent";
import type { Answer, Begin, Command } from "../../kit/steps";
import {
  settlesAcknowledgedEdit,
  type EditOwner,
  type EditRegistry,
} from "./edits";

type CheckCommand = Command<
  "computer.verify-workspace" | "computer.check-folder"
>;
type EditCommand = Command<
  "computer.apply-workspace-edit" | "computer.observe-workspace-edit"
>;

/**
 * The readback binding a workspace verification or folder check must record
 * before it is sent, or null when the snapshot cannot supply one.
 */
export function workspaceReadbackFor(
  command: CheckCommand,
  before: WindowSnapshot,
): WorkspaceReadbackBinding | null {
  if (before.configuration?.status === "ready" && before.buildId)
    return workspaceReadbackBinding(
      before.configuration.settings,
      before.buildId,
      command,
    );
  return null;
}

/**
 * The owner a prepared workspace edit preview may be retained under, with the
 * preview it came from, or null when the reply no longer owns the window.
 */
export function workspaceEditPreviewOwner(
  command: Command<"computer.prepare-workspace-edit">,
  value: ProductConfigurationEvidence | undefined,
  before: WindowSnapshot,
  current: WindowSnapshot,
  revision: number | null,
  latest: boolean,
): Readonly<{
  preview: Extract<
    ProductConfigurationEvidence,
    { kind: "computer.workspace-edit-preview" }
  >;
  owner: EditOwner;
}> | null {
  if (
    value?.kind === "computer.workspace-edit-preview" &&
    value.workspaceId === command.workspaceId &&
    before.configuration?.status === "ready" &&
    current.configuration?.status === "ready" &&
    latest &&
    revision === before.configuration.settings.revision &&
    before.buildId &&
    before.buildId === current.buildId &&
    before.configuration.settings.computer.computerId ===
      current.configuration.settings.computer.computerId &&
    before.configuration.settings.computer.generation ===
      current.configuration.settings.computer.generation &&
    current.status === "current"
  )
    return {
      preview: value,
      owner: {
        buildId: before.buildId,
        computerId: before.configuration.settings.computer.computerId,
        generation: before.configuration.settings.computer.generation,
      },
    };
  return null;
}

/** The unknown intent an acknowledged edit restores for its original submit. */
export function settledOriginalPatch(
  state: WindowSnapshot,
  acknowledged: {
    submitted: { intention: string };
    state: Intent["state"];
    code: string | null;
  },
): Change | null {
  const original = state.intents[acknowledged.submitted.intention];
  if (original?.state !== "unknown") return null;
  return {
    intents: {
      ...state.intents,
      [original.id]: {
        id: original.id,
        state: acknowledged.state,
        code: acknowledged.code,
      },
    },
  };
}

/** Remembers what each check was asked of, for the read that may confirm it. */
export const checkFolder =
  (checks: Map<string, WorkspaceReadbackBinding>): Begin<CheckCommand> =>
  (command, intention) => ({
    prepare(now) {
      const binding = workspaceReadbackFor(command, now);
      if (binding) checks.set(intention, binding);
      return null;
    },
  });

function delivered(
  command: EditCommand,
  { outcome, latest }: Answer,
): Change | null {
  const delivery = workspaceEditToAcknowledge(command, outcome);
  return delivery && latest ? { workspaceEditDelivery: delivery } : null;
}

export const prepareEdit =
  (
    edits: Pick<EditRegistry, "retainPreview">,
  ): Begin<Command<"computer.prepare-workspace-edit">> =>
  (command, intention) => ({
    settle({ evidence, before, now, revision, latest }) {
      const previewing = workspaceEditPreviewOwner(
        command,
        evidence,
        before,
        now,
        revision,
        latest,
      );
      return previewing &&
        edits.retainPreview(previewing.preview, previewing.owner) ===
          "unconfirmed"
        ? { ends: unknown(intention, "WORKSPACE_EDIT_PREVIEW_UNCONFIRMED") }
        : null;
    },
  });

export const applyEdit =
  (
    edits: Pick<EditRegistry, "submit">,
  ): Begin<Command<"computer.apply-workspace-edit">> =>
  (command, intention) => ({
    // A workspace edit that was already consumed cannot be applied twice.
    prepare: (now) =>
      edits.submit(command.operationId, intention, now) === "consumed"
        ? { ends: refused(intention, "WORKSPACE_EDIT_ALREADY_CONSUMED") }
        : null,
    deliver: (answer) => delivered(command, answer),
  });

export const observeEdit =
  (
    edits: Pick<EditRegistry, "forgetObserved" | "observe">,
  ): Begin<Command<"computer.observe-workspace-edit">> =>
  (command) => ({
    prepare() {
      edits.forgetObserved(command.operationId);
      return null;
    },
    deliver: (answer) => delivered(command, answer),
    settle({ before, outcome, evidence, revision, latest }, result) {
      // Only this parsed command reply can supply settlement evidence. Ambient
      // snapshots, delivery IDs and another intention's evidence cannot.
      edits.observe(command.operationId, {
        before,
        delivery: workspaceEditToAcknowledge(command, outcome),
        settled: revision !== null && latest,
        result,
        value: evidence,
      });
      return null;
    },
  });

export const acknowledgeEdit =
  (
    edits: Pick<EditRegistry, "observed" | "forgetObserved">,
  ): Begin<Command<"computer.ack-workspace-edit">> =>
  ({ operationId }) => {
    let acknowledged: ReturnType<EditRegistry["observed"]>;
    return {
      prepare() {
        acknowledged = edits.observed(operationId);
        return null;
      },
      deliver: ({ outcome, before, now }) =>
        outcome.kind === "applied" &&
        before.workspaceEditDelivery === operationId
          ? { deliveredEdits: [...(now.deliveredEdits ?? []), operationId] }
          : null,
      settle({ before, now, revision, latest }, result) {
        if (
          result.state !== "applied" ||
          revision === null ||
          !latest ||
          !settlesAcknowledgedEdit(acknowledged, operationId, before, now)
        )
          return null;
        // Retain both the submitted identity and the original dispatch latch.
        // Settlement permits a NEW operation, never another original Apply.
        edits.forgetObserved(operationId);
        return { change: settledOriginalPatch(now, acknowledged) };
      },
    };
  };
