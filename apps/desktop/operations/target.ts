import { createHash } from "node:crypto";
import {
  OperationEntrySchema,
  OperationTargetSchema,
  type OperationEntry,
} from "../ipc/operations/row";
import {
  OperationWorkspaceLabelsSchema,
  type OperationMetadata,
} from "./recorder";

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

/**
 * The digest by which the log's owner tells which names it resolved rows under,
 * taken as it takes it (apps/engine/modules/computer/domain/audit, Names).
 */
export function namesDigest(workspaces: OperationWorkspaceLabels): string {
  const digest = createHash("sha256");
  OperationWorkspaceLabelsSchema.parse(
    workspaces.map(({ workspaceId, label }) => ({ workspaceId, label })),
  )
    .map(({ workspaceId, label }) => ({
      identity: workspaceIdentity(workspaceId),
      label,
    }))
    // By identity alone: two names of one workspace stay as they stand.
    .sort(
      (a, b) =>
        Number(a.identity > b.identity) - Number(a.identity < b.identity),
    )
    .forEach(({ identity, label }) =>
      digest.update(`${identity}\0${label}\0`, "utf8"),
    );
  return digest.digest("hex");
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
 * The log's owner resolves rows under the names it was told, and says with
 * every answer which. Rows it answered under other names than the owner holds
 * now are resolved here, validating raw targets before the display schema can
 * normalize caller IDs.
 */
export function resolveOperationEntries(
  entries: readonly OperationEntry[],
  workspaces: OperationWorkspaceLabels,
): OperationEntry[] {
  const index = labelIndex(workspaces);
  return entries.map((entry) =>
    OperationEntrySchema.parse({
      ...entry,
      target: resolveOperationTarget(entry.target, index),
    }),
  );
}
