// The Computer half of the hunt model: whose call it is, which task it belongs
// to and whether the path is granted. The product's policy is Go's
// (apps/engine/modules/computer/domain/authority); nothing shipped imports this.
import {
  failure,
  success,
  type Result,
} from "../../src/pkg/kernel/domain/result";

export type AuthorityErrorCode =
  | "AUTHORITY_OWNER_MISMATCH"
  | "AUTHORITY_TASK_MISMATCH"
  | "AUTHORITY_EXPIRED"
  | "AUTHORITY_PATH_DENIED";

export type Caller = Readonly<{
  ownerId: string;
  sessionId: string;
  taskId: string;
  generation: number;
}>;

export type Grant = Caller & Readonly<{ root: string; expiresAt: number }>;

export function authorizeRead(
  grant: Grant,
  caller: Caller,
  path: string,
  now: number,
): Result<null, AuthorityErrorCode> {
  if (caller.ownerId !== grant.ownerId)
    return failure("AUTHORITY_OWNER_MISMATCH");
  if (
    caller.sessionId !== grant.sessionId ||
    caller.taskId !== grant.taskId ||
    caller.generation !== grant.generation
  )
    return failure("AUTHORITY_TASK_MISMATCH");
  if (now > grant.expiresAt) return failure("AUTHORITY_EXPIRED");
  return path.startsWith(`${grant.root}/`)
    ? success(null)
    : failure("AUTHORITY_PATH_DENIED");
}
