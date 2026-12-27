// What the scripted engine of the MCP golden transcripts answers when a
// scenario says nothing else: the smallest answer of each method that the
// server accepts. Synthetic values only.
import { createHash } from "node:crypto";

type Fields = Record<string, unknown>;

export const challenge = "synthetic-challenge";
export const sha256 = (text: string) =>
  createHash("sha256").update(text).digest("hex");

export const taskId = "t-000000000000000000000001";
export const revision = "0123456789abcdef0123456789abcdef01234567";
export const codexSelection = {
  binding: {
    provider: "codex",
    profileId: "profile",
    hostId: "codex",
    projectId: "project",
    workspaceId: "workspace",
    project: {
      path: "/work/project",
      device: "1",
      inode: "2",
      gitCommonDirectory: "/work/project/.git",
    },
    writer: {
      path: "/work/project",
      device: "1",
      inode: "2",
      gitCommonDirectory: "/work/project/.git",
    },
    modelAlias: "scripted",
    model: "scripted",
    effort: "",
    configDigest: "synthetic",
  },
  reference: { threadId: "thread-1", turnId: "turn-1" },
};

const root = "/work/project";
const approvedRoot = { path: root, device: "1", inode: "2" };
export const receipt = (change: Fields = {}) => ({
  state: "known",
  code: "",
  reference: { threadId: "thread-1", turnId: "turn-1" },
  lifecycle: "running",
  result: "",
  cancelRequested: false,
  ...change,
});
const capabilities = {
  create: true,
  continue: true,
  resume: false,
  message: true,
  cancel: true,
};
const row = {
  taskId,
  dispatchId: "dispatch-1",
  lifecycle: "running",
  cancelRequested: false,
  revision: "1",
};

/** A command as Go reports it once it ended, `out` read from the offset asked. */
export function command(body: Fields, out: Buffer, change: Fields = {}) {
  const offset = Number(body.stdoutOffset);
  const window = out.subarray(offset, offset + 64 * 1024);
  return {
    execution: body.execution,
    callId: body.callId,
    operationId: body.operationId,
    handle: body.handle,
    state: "terminal",
    rootState: "exited",
    rootWaited: true,
    exitCode: 0,
    exitSignal: 0,
    groupCleanup: "confirmed",
    descendantCleanup: "confirmed",
    stdoutBase64: window.toString("base64"),
    stderrBase64: "",
    stdoutOffset: body.stdoutOffset,
    stderrOffset: body.stderrOffset,
    stdoutNext: String(offset + window.length),
    stderrNext: body.stderrOffset,
    stdoutBytes: String(out.length),
    stderrBytes: "0",
    outputLimitReached: false,
    outputDrained: true,
    cancelRequested: false,
    timedOut: false,
    authorityLost: false,
    ...change,
  };
}

export const running = (body: Fields, out: Buffer) =>
  command(body, out, {
    state: "running",
    rootState: "running",
    rootWaited: false,
    exitCode: undefined,
    supervisorState: "running",
    groupCleanup: "pending",
    descendantCleanup: "pending",
    outputDrained: false,
  });

function mutation(
  method: string,
  body: Fields,
  operationId: string,
  binding: Fields,
) {
  const kind = method.split(".").at(-1)!;
  const operation = kind === "read" ? "write" : kind;
  const { relativePath } = body;
  // A write's receipt is of the content sent; an edit's is any.
  const written = typeof body.content === "string" ? body.content : "after";
  return {
    execution: body.execution,
    callId: body.callId,
    workspaceId: body.workspaceId,
    relativePath,
    operationId,
    computerGeneration: "1",
    origin: {
      binding,
      execution: body.execution,
      callId: body.callId,
      operation,
    },
    phase: "completed",
    publication: "durable",
    ...(operation === "remove"
      ? {
          removeReceipt: {
            operation,
            relativePath,
            beforeSHA256: body.expectedSHA256,
          },
        }
      : {
          receipt: {
            operation,
            relativePath,
            bytes: String(Buffer.byteLength(written)),
            replacements:
              operation === "edit" ? (body.edits as unknown[]).length : 0,
            ...(body.expectedSHA256 === undefined
              ? {}
              : { beforeSHA256: body.expectedSHA256 }),
            afterSHA256: sha256(written),
          },
        }),
  };
}

function verification(method: string, body: Fields, launch: Fields) {
  const { binding, execution } = launch;
  const state = { binding };
  if (method === "computer.connector.verification")
    return {
      ...state,
      ...(body.checkId === undefined ? {} : { checkId: body.checkId }),
    };
  const catalogue = method === "computer.connector.catalogueverify";
  const made = {
    binding,
    execution,
    challengeSha256: sha256(String(body.challenge)),
    ...(catalogue ? {} : { workspaceId: body.workspaceId }),
    callIdSha256: "0".repeat(64),
    ...(catalogue
      ? { workspaceCount: 0 }
      : { entryCount: 0, truncated: false }),
  };
  return {
    ...state,
    [catalogue ? "catalogueReceipt" : "receipt"]: made,
    receiptSha256: sha256(JSON.stringify(made)),
  };
}

export function answerData(
  method: string,
  body: Fields,
  operationId: string | undefined,
  launch: Readonly<{ binding: Fields; execution: Fields }>,
): unknown {
  switch (method) {
    case "computer.workspace.catalogue":
      return {
        ...body,
        workspaces: [{ workspaceId: "workspace", root, approvedRoot }],
        consistency: "per_workspace",
        next: "computer_workspace_bootstrap",
      };
    case "computer.workspace.bootstrap":
      return {
        ...body,
        root,
        approvedRoot,
        scope: "subtree",
        complete: true,
        instructions: [
          {
            status: "read",
            relativePath: "AGENTS.md",
            text: "Synthetic rule.\n",
            bytes: "16",
          },
          { status: "not_found", relativePath: "src/AGENTS.md" },
        ],
        coverage: "root_to_directory",
        consistency: "per_file",
        precedence: "nearest_last",
      };
    case "computer.workspace.list":
      return { ...body, entries: ["a.ts", "src/"], truncated: false };
    case "computer.workspace.read": {
      const { range, ...asked } = body;
      const text = "synthetic\n";
      return {
        ...asked,
        text,
        bytes: String(text.length),
        sha256: range === undefined ? sha256(text) : "",
        ...(range === undefined
          ? {}
          : {
              fileSha256: sha256(text),
              page: {
                offset: (range as { offset: string }).offset,
                size: "20",
                nextOffset: "10",
              },
            }),
      };
    }
    case "computer.workspace.search":
      return {
        ...body,
        matches: [
          { path: "a.ts", line: "1", text: "needle here", truncated: false },
        ],
        resultLimited: false,
        scanLimited: false,
      };
    case "computer.workspace.write":
    case "computer.workspace.edit":
    case "computer.workspace.remove":
      return mutation(method, body, operationId!, launch.binding);
    case "computer.workspace.mutation.read": {
      const { operationId: asked, ...rest } = body;
      return mutation(method, rest, asked as string, launch.binding);
    }
    case "computer.process.start":
      return {
        execution: body.execution,
        callId: body.callId,
        operationId,
        handle: "process-1",
      };
    case "computer.process.read":
      return command(body, Buffer.from("synthetic output\n"));
    case "computer.process.cancel":
      return {
        execution: body.execution,
        callId: body.callId,
        operationId: body.operationId,
        handle: body.handle,
        cancelOperationId: operationId,
        status: "requested",
      };
    case "computer.connector.verification":
    case "computer.connector.verify":
    case "computer.connector.catalogueverify":
      return verification(method, body, launch);
    case "operation.log.lookup":
      return {
        status: "found",
        stage: "target",
        reason: "link_not_supported",
      };
    case "task.codex.selected.read":
      return {
        selection: codexSelection,
        lifecycle: "completed",
        text: body.includeResult === true ? "Synthetic result." : "",
        source: "stored",
        snapshot: "non_atomic",
        retained: false,
        resultEvidence: "provider_history",
      };
    case "task.handoff.catalogue":
      return {
        projects: [
          {
            projectId: "project",
            workspaceId: "workspace",
            folder: root,
            revision,
            provider: "codex",
            model: "scripted",
            sandbox: "workspace-write",
            approvalPolicy: "on-request",
            expiresAt: "2099-01-01T00:00:00Z",
            see: true,
            control: true,
            capabilities,
          },
        ],
      };
    case "task.handoff.list":
      return { rows: [row] };
    case "task.handoff.status":
      return {
        row,
        reference: receipt().reference,
        capabilities,
        mayNeedApproval: true,
        observed: true,
      };
    case "task.handoff.result":
      return {
        taskId: body.taskId,
        dispatchId: body.dispatchId,
        lifecycle: "running",
        retained: true,
        observed: true,
        text: "Synthetic result.",
      };
    case "task.handoff.operation":
      return {
        operationId: body.operationId,
        action: "create",
        taskId,
        accepted: true,
        receipt: receipt(),
      };
    case "task.handoff.create":
    case "task.handoff.continue":
      return {
        taskId,
        dispatchId: operationId,
        accepted: true,
        receipt: receipt(),
      };
    case "task.handoff.message":
      return { taskId, accepted: true, receipt: receipt() };
    case "task.handoff.stop":
      return {
        taskId,
        receipt: receipt({ cancelRequested: true }),
        requested: true,
        ended: false,
      };
    default:
      throw new Error("no scripted answer for " + method);
  }
}
