import { createHash } from "node:crypto";
import { isDeepStrictEqual } from "node:util";
import {
  OperationEntrySchema,
  OperationTargetSchema,
  OperationWorkspaceLabelsSchema,
  OperationsSnapshotSchema,
  type OperationEntry,
  type OperationMetadata,
  type OperationsSnapshot,
} from "../renderer/operations-contract";

export type OperationWorkspaceLabels = readonly {
  workspaceId: string;
  label: string;
}[];
export const unknownWorkspace = "[unknown workspace]";

/** Only hash an exact, validated configured ID, never arbitrary caller text. */
function workspaceIdentity(workspaceId: string): string {
  return createHash("sha256").update(workspaceId, "utf8").digest("hex");
}

type ResolvedLabel = Readonly<{ identity: string; label: string }>;
/** The owner's labels by the identity a stored row carries; null where two
 * claim one: an ambiguous index cannot establish a workspace binding. */
type LabelIndex = ReadonlyMap<string, ResolvedLabel | null>;

function labelIndex(workspaces: OperationWorkspaceLabels): LabelIndex {
  const labels = OperationWorkspaceLabelsSchema.parse(
    workspaces.map(({ workspaceId, label }) => ({ workspaceId, label })),
  );
  const index = new Map<string, ResolvedLabel | null>();
  for (const { workspaceId, label } of labels) {
    const identity = workspaceIdentity(workspaceId);
    index.set(identity, index.has(identity) ? null : { identity, label });
  }
  return index;
}

/** Persisted targets carry opaque identity and owner labels. A read must prove
 * identity, never a name. */
function resolveOperationTarget(
  target: OperationMetadata["target"] & { workspaceIdentity?: unknown },
  index: LabelIndex,
) {
  const {
    workspace: supplied,
    relativePath,
    workspaceIdentity: suppliedIdentity,
    ...rest
  } = target;
  const workspace =
    typeof suppliedIdentity === "string"
      ? index.get(suppliedIdentity)
      : undefined;
  return OperationTargetSchema.parse({
    ...rest,
    ...(supplied === undefined
      ? {}
      : { workspace: workspace?.label ?? unknownWorkspace }),
    ...(workspace ? { workspaceIdentity: workspace.identity } : {}),
    ...(workspace && relativePath !== undefined ? { relativePath } : {}),
  });
}

/**
 * Resolves what was read against the owner's labels, validating raw targets
 * before the display schema can normalize caller IDs. The whole log is read
 * every 1.5 seconds: a row is resolved once for one set of labels, so both the
 * rows and the labels given must not be changed afterwards. New labels leave a
 * row that reads the same as the object it was, so only the others are sent on.
 */
export function operationResolver(): (
  snapshot: OperationsSnapshot,
  workspaces: OperationWorkspaceLabels,
) => OperationsSnapshot {
  let told: OperationWorkspaceLabels | undefined;
  let index: LabelIndex | undefined;
  let rows = new WeakMap<OperationEntry, OperationEntry>();
  let earlier = rows;
  return (snapshot, workspaces) => {
    if (workspaces !== told) {
      told = workspaces;
      index = undefined;
      earlier = rows;
      rows = new WeakMap();
    }
    const entries = snapshot.entries.map((entry) => {
      let row = rows.get(entry);
      if (!row) {
        index ??= labelIndex(workspaces);
        row = OperationEntrySchema.parse({
          ...entry,
          target: resolveOperationTarget(entry.target, index),
        });
        const was = earlier.get(entry);
        if (was && isDeepStrictEqual(was, row)) row = was;
        rows.set(entry, row);
      }
      return row;
    });
    // Everything but the rows, which are checked above.
    const rest = OperationsSnapshotSchema.parse({ ...snapshot, entries: [] });
    return { ...rest, entries };
  };
}
