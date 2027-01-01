import type { ProductConfigurationResult } from "../../../ipc/configuration/contract";
import type { FolderPreview, FolderMutation } from "../../../bridge/wire";

export type Evidence = Extract<
  ProductConfigurationResult,
  { ok: true }
>["evidence"];

export function preview(found: FolderPreview): Evidence {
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

export function mutation(found: FolderMutation): Evidence {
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
