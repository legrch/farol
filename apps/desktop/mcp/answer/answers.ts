// What an answer that is not ok says in words, read by the model that decides
// the next call: what is known to have happened, and the one next step. Added
// beside the status and code, never in their place. The words are fixed: no
// path, ID or name goes into them. answers.test.ts holds every code with its
// answer; a code it does not hold fails there.

// What a tool can do to the owner's Mac or tasks, which decides what an answer
// that is not ok can leave open.
type Kind = "change" | "start" | "cancel" | "task" | "read";

export const toolKinds: Readonly<Record<string, Kind>> = {
  computer_workspace_write: "change",
  computer_workspace_edit: "change",
  computer_workspace_remove: "change",
  computer_shell_start: "start",
  computer_shell_cancel: "cancel",
  coding_task_create: "task",
  coding_task_message: "task",
  coding_task_continue: "task",
  coding_task_stop: "task",
  computer_connection_status: "read",
  computer_workspace_catalogue: "read",
  computer_workspace_bootstrap: "read",
  computer_workspace_list: "read",
  computer_workspace_read: "read",
  computer_workspace_diagnostic_read: "read",
  computer_workspace_search: "read",
  computer_mutation_read: "read",
  computer_shell_read: "read",
  codex_selected_thread_read: "read",
  coding_project_list: "read",
  coding_task_list: "read",
  coding_task_status: "read",
  coding_task_operation_read: "read",
};

// The reads that look back at an effect: their own failure tells nothing of it,
// and an outcome they answer as unknown never says to do the effect again.
const readsBack: Readonly<Record<string, readonly [string, string]>> = {
  computer_mutation_read: [
    "whether that change was made",
    "Do not send that change again: read the file and compare.",
  ],
  computer_shell_read: [
    "what the command did",
    "Do not start that command again, with this operationId or a new one.",
  ],
  coding_task_operation_read: [
    "what became of that request",
    "Do not send that request again under a new operationId.",
  ],
};

// Nothing happened in this call, and it may have happened.
const not: Readonly<Record<Exclude<Kind, "read">, string>> = {
  change: "This call changed nothing.",
  start: "This call started nothing.",
  cancel:
    "This call cancelled nothing. Read the command with computer_shell_read for how it stands.",
  task: "This call did not do what was asked.",
};
// A start or a change can be refused ahead of the check that knows its
// operation ID ran before: where this connection sent the ID before and that
// call may have had its effect, the refusal points at it.
export const before: Partial<Record<Kind, string>> = {
  change:
    "An earlier call with this operationId may have made the change: read it with computer_mutation_read.",
  start:
    "An earlier call with this operationId may have run the command: read it with computer_shell_read by its handle.",
  task: "An earlier call with this operationId may have been carried out: read it with coding_task_operation_read.",
};
const stopRefused =
  "This call did not stop the turn. Read coding_task_status before any other request.";
// The record under this ID is the next step, and it says the rest.
const recordFirst = new Set([
  "COMPUTER_MUTATION_OPERATION_CONFLICT",
  "TASK_OPERATION_IN_PROGRESS",
]);
const maybe: Readonly<Record<Exclude<Kind, "read">, string>> = {
  change:
    "The change may have been made: do not send it again. Read it with computer_mutation_read first.",
  start:
    "The command may have started: do not start it again, with this operationId or a new one. No handle came back to read it by, so check what it would have changed, or ask the owner.",
  cancel:
    "The cancel may or may not have reached the command: do not send it again. Read the command with computer_shell_read.",
  task: "The request may have reached the provider: do not send it again under a new operationId. Read it with coding_task_operation_read and this one.",
};
const again: Partial<Record<Kind, string>> = {
  change: "A new attempt needs a new operationId.",
  start: "A new attempt needs a new operationId.",
  task: "A new request needs a new operationId.",
};
// The owner's access refuses: a new attempt is for after they changed it.
const denied =
  "AUTHORITY_PATH_DENIED AUTHORITY_CAPABILITY_DENIED AUTHORITY_COMMAND_DENIED AUTHORITY_NETWORK_DENIED AUTHORITY_MUTATION_OWNERSHIP_DENIED";
// Refusals that say not to try again: no new attempt is offered with them.
const final = new Set([
  "WORKSPACE_METADATA_NOT_KEPT",
  "PROCESS_FILESYSTEM_UNSUPPORTED",
]);

function table(
  rows: readonly (readonly [string, string])[],
): ReadonlyMap<string, string> {
  return new Map(
    rows.flatMap(([codes, text]) =>
      codes.split(" ").map((code) => [code, text] as const),
    ),
  );
}

const stopping = "COMPUTER_MCP_STOPPING";

// The link to Farol: said also where the outcome is not known, since the read
// that would settle it needs the link.
const link = table([
  [
    "connector_unavailable handshake_required backend_unavailable connector_closed connector_timeout connector_transport_closed connector_transport_ended connector_transport_failed connector_truncated_frame connector_protocol_violation connector_protocol_refused connector_already_used crossed_connector_ack invalid_connector_ack invalid_connector_hello invalid_backend_identity wrong_backend_identity crossed_response_id crossed_response_context invalid_connector_response uncorrelated_effect_response response_timeout computer_transport_failed COMPUTER_CONNECTOR_UNAVAILABLE",
    "Farol did not answer over this connection. If calls keep failing, ask the owner to reconnect: Setup → Connect this Mac, Disconnect, then Connect.",
  ],
]);

// What a call in the form of the other command mode is told: the mode in force
// and the form that it takes.
export const startsFull =
  'Nothing started. Commands are set to Full access. To run this command without a sandbox, send it under the same operationId with access="full" and without write. Otherwise do not run it.';
export const startsWorkspace =
  'Nothing started. Commands are set to Workspace only. To run this command in the sandbox, send it under the same operationId with workspaceId, a relativeCwd inside that workspace and write set to true or false, without access="full" and without keepStdinOpen (input stays open only under Full access). It then has no network. Otherwise do not run it.';
export const readsWorkspace =
  "Nothing was read. Commands are set to Workspace only: read with the same operationId and handle, stdoutOffset and stderrOffset up to 4194304 and without tail.";
// The engine's own refusal, where the form in force is not known here.
const accessMismatch =
  "This request does not fit the command access in force. Use the form that computer_shell_start describes for the mode the owner has set.";
const causes = table([
  ["PROCESS_ACCESS_MISMATCH", accessMismatch],
  [
    stopping,
    "Farol is stopping this connection, for a Stop, a change of access or a quit. After a change of folders or access it connects again by itself once the folders pass their check, so wait a moment before the next call. If calls still fail, ask the owner to connect this Mac in Setup → Connect this Mac.",
  ],
  [
    "computer_mcp_aborted_before_dispatch computer_mcp_aborted_after_dispatch WORKSPACE_REQUEST_CANCELLED WORKSPACE_MUTATION_CANCELLED TASK_REQUEST_CANCELLED PROCESS_CANCELLED",
    "The call was cancelled before it finished.",
  ],
  [
    "computer_mcp_handler_failed owner_outcome_unknown",
    "Farol failed while handling this call.",
  ],
  [
    "backpressure handler_backpressure request_deadline_expired",
    "Farol is busy: wait a few seconds before the next call.",
  ],
  [
    "invalid_computer_result crossed_computer_response invalid_connector_mutation_response invalid_connector_process_response selected_codex_read_response_crossed selected_codex_read_response_invalid crossed_connector_verification invalid_connector_verification crossed_connector_status_check connector_mutation_result_crossed owner_output_invalid",
    "Farol's answer did not pass its check, so it is not shown. Tell the owner if it happens again.",
  ],
  [
    "owner_output_bound",
    "The answer is too large to send: ask for a smaller part.",
  ],
  [
    "capability_unavailable connector_method_unsupported",
    "This connection does not offer this: tell the owner.",
  ],
  [
    "invalid_computer_request invalid_computer_call invalid_connector_mutation_request invalid_connector_process_request invalid_bootstrap_request invalid_catalogue_request invalid_list_request invalid_read_request invalid_search_request invalid_ingress_request invalid_request invalid_request_frame oversized_request invalid_deadline duplicate_request_id reserved_request_id selected_codex_read_input_invalid invalid_connector_status_check_id COMPUTER_INVALID_REQUEST COMPUTER_PATH_INVALID COMPUTER_CONTRACT_INVALID WORKSPACE_INVALID_REQUEST PROCESS_INPUT_INVALID TASK_INPUT_INVALID TASK_RUNTIME_INPUT_INVALID TASK_INVALID",
    "Farol does not take these arguments: correct them. A path is relative to the workspace and has no '..'.",
  ],
  [
    "AUTHORITY_EXPIRED",
    "This call ran out of time, or the access this connection was given has expired. If the next call fails the same way, ask the owner to connect this Mac again in Setup → Connect this Mac.",
  ],
  [
    "AUTHORITY_OWNER_MISMATCH AUTHORITY_TASK_MISMATCH AUTHORITY_COMPUTER_MISMATCH AUTHORITY_INFLATION_DENIED COMPUTER_PARTICIPANT_NOT_FOUND COMPUTER_APPROVAL_NOT_FOUND COMPUTER_APPROVAL_INVALID COMPUTER_WORKSPACE_CONTEXT_CHANGED",
    "Access changed since this connection started. Call computer_workspace_catalogue; if it fails the same way, ask the owner to connect this Mac again in Setup → Connect this Mac.",
  ],
  [
    denied,
    "The owner's access does not allow this here (computer_workspace_catalogue lists the folders approved now). Do not work around it: ask the owner, who sets Access and Commands in Setup → Workspaces.",
  ],
  [
    "AUTHORITY_CHANGE_IN_PROGRESS",
    "The owner is changing access: wait a moment before the next call. The connection may drop meanwhile and come back by itself: if calls keep failing, ask the owner to connect this Mac in Setup → Connect this Mac.",
  ],
  [
    "AUTHORITY_STOP_UNFINISHED",
    "An earlier change of access did not finish: ask the owner to quit Farol and open it again.",
  ],
  [
    "COMPUTER_AUTHORITY_STORE_UNAVAILABLE COMPUTER_APPROVAL_STORE_UNAVAILABLE COMPUTER_MUTATION_STORE_UNAVAILABLE COMPUTER_MUTATION_FINGERPRINT_FAILED SETTINGS_UNAVAILABLE",
    "Farol could not read its own records. If it happens again, ask the owner to restart Farol.",
  ],
  [
    "COMPUTER_SUMMARY_PHASE_ACTIVE",
    "Farol takes no such call while it makes a summary: wait until that ends.",
  ],
  [
    "COMPUTER_EXECUTION_FENCE_UNREADABLE COMPUTER_EXECUTION_FENCE_RELEASE_FAILED COMPUTER_EXECUTION_FENCE_ROOT_UNSAFE COMPUTER_FENCE_UNHELD",
    "Farol cannot confirm that it may run now: ask the owner to restart Farol.",
  ],
  [
    "WORKSPACE_EDIT_NO_MATCH",
    "An oldText is not in the file as written. Read it again and copy the text.",
  ],
  [
    "WORKSPACE_EDIT_NOT_UNIQUE",
    "An oldText occurs more than once. Include surrounding lines until it occurs once.",
  ],
  ["WORKSPACE_EDIT_OVERLAP", "Two edits cover the same text. Merge them."],
  [
    "WORKSPACE_MUTATION_CONFLICT",
    "The file already exists or is not what expectedSha256 says. Read it again: it may already hold the change.",
  ],
  [
    "WORKSPACE_METADATA_NOT_KEPT",
    "The file has permissions, flags or attributes that a replacement cannot keep, so it is left as it was: do not try again, tell the owner.",
  ],
  ["WORKSPACE_NOT_TEXT", "Not a UTF-8 text file: this tool cannot use it."],
  [
    "WORKSPACE_NOT_FOUND",
    'Nothing at this path. List the folder for the exact name. If the workspace\'s own "." is not found, its folder was moved or removed: ask the owner to check it in Setup → Workspaces.',
  ],
  [
    "WORKSPACE_NOT_A_FILE",
    "This path is not an ordinary file. List its folder for what is there.",
  ],
  [
    "WORKSPACE_FILE_TOO_LARGE",
    "The file is larger than this tool takes: tell the owner.",
  ],
  [
    "WORKSPACE_PATH_REFUSED",
    "Farol does not open this path: it is excluded, is a link or has more than one, or macOS does not allow it. Use another path, or ask the owner.",
  ],
  [
    "WORKSPACE_ROOT_CHANGED",
    "The workspace folder was moved or replaced: ask the owner to check it in Setup → Workspaces.",
  ],
  [
    "WORKSPACE_RACE_DETECTED COMPUTER_INSTRUCTIONS_CHANGED",
    "A file changed while Farol read it: call again.",
  ],
  [
    "WORKSPACE_SEARCH_TIMEOUT",
    "The search ran out of time and returned nothing. Search a smaller folder.",
  ],
  [
    "WORKSPACE_POLICY_TOO_LARGE",
    "The workspace's ignore or exclusion rules are too large for Farol: ask the owner.",
  ],
  [
    "WORKSPACE_HELPER_FAILED WORKSPACE_HELPER_UNTRUSTED WORKSPACE_INTERPRETER_UNTRUSTED",
    "Farol's file helper did not work on this Mac: tell the owner.",
  ],
  [
    "COMPUTER_INSTRUCTION_BYTE_LIMIT COMPUTER_INSTRUCTION_DEPTH_LIMIT",
    "The instructions are too much to load at once: read the AGENTS.md files with computer_workspace_read.",
  ],
  [
    "COMPUTER_WORKSPACE_CATALOGUE_INVALID",
    "Farol's list of workspaces is not valid: tell the owner.",
  ],
  // To a change it can be another operation that is in the way.
  [
    "COMPUTER_MUTATION_IN_PROGRESS",
    "Farol is busy with a change: wait a moment before the next call.",
  ],
  [
    "COMPUTER_MUTATION_OPERATION_CONFLICT",
    "This operationId was used before. Read what that did with computer_mutation_read before you change anything.",
  ],
  [
    "COMPUTER_MUTATION_OPERATION_NOT_FOUND",
    "Farol has no record of this operationId here. A change still on its way is not recorded yet: read the file before you send it again.",
  ],
  [
    "PROCESS_NATIVE_REFUSED PROCESS_NATIVE_UNAVAILABLE",
    "macOS did not let the command run (see nativeRefusalReason): tell the owner.",
  ],
  [
    "PROCESS_PREPARATION_UNAVAILABLE",
    "Farol could not prepare a command here. See with computer_workspace_list that the workspace and relativeCwd are still there; if they are, ask the owner.",
  ],
  [
    "PROCESS_UNAVAILABLE PROCESS_ADMISSION_UNAVAILABLE PROCESS_PREPARATION_PENDING PROCESS_PREPARATION_DEADLINE PROCESS_START_PENDING PROCESS_NOT_PREPARED",
    "Farol cannot do this with a command now. If it happens again, ask the owner.",
  ],
  [
    "PROCESS_PREPARATION_POLICY_MISMATCH PROCESS_PREPARATION_AUTHORIZATION_CHANGED",
    "The workspace or its access changed meanwhile: call computer_workspace_catalogue again; if it fails the same way, ask the owner to check Commands for this workspace in Setup → Workspaces.",
  ],
  // Go refuses a command where any folder of the connection owes its check.
  [
    "PROCESS_PREPARATION_WORKSPACE_STALE",
    "A command needs a passed check of every folder of this connection, not only the one it runs in. Ask the owner to open Setup → Workspaces and press Check access on each folder that has not passed, or to select Commands there if it is not selected.",
  ],
  [
    "PROCESS_PREPARATION_SCOPE_REFUSED",
    "Commands may not run here: the folder may no longer be approved (computer_workspace_catalogue lists those that are), or a command may not start in this relativeCwd. Otherwise ask the owner.",
  ],
  [
    "PROCESS_FILESYSTEM_UNSUPPORTED",
    "Farol cannot run commands on the disk this workspace is on: do not try again, tell the owner.",
  ],
  [
    "PROCESS_INVOCATION_CONFLICT PROCESS_INVOCATION_MISMATCH PROCESS_OPERATION_MISMATCH",
    "This operationId belongs to another command: read that one before you start anything.",
  ],
  [
    "PROCESS_HANDLE_MISMATCH",
    "This handle does not belong to this operationId: use the pair computer_shell_start returned.",
  ],
  [
    "PROCESS_CONTROL_LIFETIME_MISMATCH",
    "An earlier connection started this command: it can be read, not cancelled, and stops after 10 minutes at most.",
  ],
  ["PROCESS_ALREADY_EXITED", "The command had already ended."],
  [
    "PROCESS_RESULT_UNAVAILABLE",
    "Farol holds no result for this command. That does not show it never ran: do not start it again to find out.",
  ],
  [
    "TASK_NOT_FOUND",
    "This connection is shown no such task: call coding_task_list.",
  ],
  [
    "TASK_OPERATION_CONFLICT",
    "This operationId was used for another request: read that one with coding_task_operation_read.",
  ],
  [
    "TASK_OPERATION_IN_PROGRESS",
    "Farol is still at this operationId: do not send it again; read it with coding_task_operation_read in a moment.",
  ],
  [
    "TASK_PROJECT_BUSY",
    "A task already works in this folder, or in one inside or around it: see it with coding_task_list.",
  ],
  [
    "TASK_REVISION_CHANGED",
    "The folder is at another revision now: call coding_project_list and use its revision.",
  ],
  [
    "TASK_STATE_REFUSED TASK_DISPATCH_CHANGED TASK_IDENTITY_MISMATCH TASK_RUNTIME_IDENTITY_MISMATCH",
    "The task is not in a state for this, or the dispatchId is not the current one: read coding_task_status.",
  ],
  [
    "TASK_CAPABILITY_UNAVAILABLE TASK_RUNTIME_CAPABILITY_UNAVAILABLE",
    "This action is not offered now: do only what capabilities names in coding_project_list or coding_task_status.",
  ],
  [
    "TASK_UNAVAILABLE TASK_RUNTIME_UNAVAILABLE TASK_RUNTIME_OWNER_UNAVAILABLE TASK_RUNTIME_AUTHORITY_UNAVAILABLE TASK_RUNTIME_PROVIDER_UNAVAILABLE TASK_RUNTIME_RESERVATION_UNAVAILABLE TASK_RUNTIME_COMPUTER_PROCESS_UNAVAILABLE TASK_RUNTIME_CODEX_ADAPTER_UNAVAILABLE TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE TASK_RUNTIME_CLAUDE_SELECTION_UNAVAILABLE",
    "Coding tasks are not available now. If it stays so, ask the owner.",
  ],
  [
    "selected_codex_read_unavailable selected_codex_read_selection_invalid",
    "The selected Codex turn cannot be read now: ask the owner.",
  ],
  [
    "COMPUTER_CONNECTION_CHECK_BUSY",
    "Farol is starting or changing the connection: wait a moment before the next call.",
  ],
  [
    "COMPUTER_CONNECTION_CHECK_REFUSED COMPUTER_CONNECTION_CHECK_SEND_UNRECORDED",
    "Farol did not count this call for a connection check: the owner can run it again in Setup → Add to ChatGPT.",
  ],
]);

// Where one tool has another next step for the same code.
const ofTool: Readonly<Record<string, string>> = {
  "computer_mutation_read COMPUTER_MUTATION_IN_PROGRESS":
    "That change is still running: do not send it again; read it with computer_mutation_read in a moment.",
  "computer_workspace_read WORKSPACE_FILE_TOO_LARGE":
    "Too large to read whole: pass offset and length to read it in pieces.",
  "computer_workspace_search WORKSPACE_FILE_TOO_LARGE":
    "Too large to search: read it in pieces with computer_workspace_read.",
  "computer_workspace_search WORKSPACE_INVALID_REQUEST":
    "The pattern is outside the RE2 subset: write [0-9], [A-Za-z_] or [ \\t] for \\d, \\w, \\s, drop \\b, keep ?, * and + off a group that holds | or a repetition, and put no repetition inside an alternative or beside another.",
  "computer_mutation_read COMPUTER_MUTATION_OPERATION_CONFLICT":
    "This operationId belongs to another change: use the workspaceId and relativePath it was sent with.",
  "coding_task_operation_read TASK_NOT_FOUND":
    "This connection is shown no such request, which does not prove that nothing ran: do not send it again; look at coding_task_list.",
  "codex_selected_thread_read TASK_UNAVAILABLE":
    "The selected Codex turn cannot be read now: ask the owner.",
};

// Where Go says why macOS or the Linux fence refused, and it is the request
// or the folder rather than the machine.
const ofReason: Readonly<Record<string, string>> = {
  cwd_fence:
    "A command cannot start in this relativeCwd: see with computer_workspace_list that the folder is there, or use another.",
  workspace_root_identity:
    "The workspace folder was moved or replaced: ask the owner to check it in Setup → Workspaces.",
};

// What Go answers to write=true in a Read only workspace.
const readOnlyStart = new Set([
  "AUTHORITY_PATH_DENIED",
  "AUTHORITY_MUTATION_OWNERSHIP_DENIED",
]);

function cause(
  tool: string,
  code: string,
  write: boolean,
  reason: string,
): string | undefined {
  if (code === "PROCESS_NATIVE_REFUSED" && Object.hasOwn(ofReason, reason))
    return ofReason[reason];
  if (tool === "computer_shell_start" && write && readOnlyStart.has(code))
    return "Farol refused writing here. If the workspace is Read only, use write=false, or ask the owner to set its Access to Read & write in Setup → Workspaces.";
  const key = `${tool} ${code}`;
  return Object.hasOwn(ofTool, key)
    ? ofTool[key]
    : (causes.get(code) ?? link.get(code));
}

/** The words for an answer of `tool` that is not ok. `write` is what a command
 * start asked for; `recorded` says that the answer carries what Farol holds;
 * `resent` that the operation ID may already have had its effect; `reason` is
 * why the system refused a command. */
export function explainFailure(
  tool: string,
  status: string,
  code: string,
  { write = false, recorded = false, reason = "", resent = false } = {},
): string {
  // A tool that is not listed is taken for the one that can leave most open.
  const kind = Object.hasOwn(toolKinds, tool) ? toolKinds[tool]! : "change";
  const why = cause(tool, code, write, reason);
  const join = (...parts: (string | undefined)[]) =>
    parts.filter(Boolean).join(" ");
  // Said first: it holds whatever the step is.
  const first = code === stopping ? why : undefined;
  const after = code === stopping ? undefined : why;
  // The sentence about a new attempt, where the cause leaves one.
  const retry = (of: Kind) => {
    const next = again[of];
    if (!next || why !== causes.get(code)) return next;
    if (final.has(code)) return undefined;
    return denied.split(" ").includes(code)
      ? "After they change it, use a new operationId."
      : next;
  };
  if (kind === "read") {
    const back = Object.hasOwn(readsBack, tool) ? readsBack[tool] : undefined;
    if (tool === "computer_mutation_read" && recorded)
      return status === "unknown"
        ? "Farol does not know whether that change was made: do not send it again. Read the file and compare."
        : join("That change was not made.", after, retry("change"));
    const nothing = back && `This says nothing about ${back[0]}.`;
    // The check of the connection may be counted by the call that looks.
    if (
      tool === "computer_connection_status" &&
      (status === "unknown" || status === "unavailable")
    )
      return join(
        first,
        "No result came back. The owner's connection check may have been counted; calling it again is safe.",
        after,
      );
    const state =
      status === "unknown"
        ? "No result came back. This read changes nothing: calling it again is safe."
        : status === "unavailable"
          ? "Nothing was read or changed: calling it again is safe."
          : status === "unsupported"
            ? "Nothing was read: do not repeat it."
            : why
              ? undefined
              : "Farol refused this read: do not repeat it as it is, tell the owner the code.";
    const noRepeat = status === "unknown" ? back?.[1] : undefined;
    return join(first, nothing, state, after, noRepeat);
  }
  if (status === "unknown")
    return join(first, maybe[kind], link.has(code) ? after : undefined);
  if (recordFirst.has(code)) return why!;
  const state = [
    tool === "coding_task_stop" ? stopRefused : not[kind],
    resent ? before[kind] : undefined,
  ];
  // A stopping Farol takes no new attempt.
  return join(first, ...state, after, first ? undefined : retry(kind));
}
