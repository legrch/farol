import { readdirSync, readFileSync } from "node:fs";
import { expect, it } from "vitest";
import { explainFailure, toolKinds, before } from "./answers.ts";

const root = new URL("../../../../", import.meta.url);
const source = (path: string) => readFileSync(new URL(path, root), "utf8");

// Where a code that a tool answers with can be written.
const goFolders = [
  "pkg/envelope",
  "pkg/server",
  "pkg/socket",
  "apps/engine/modules/computer/inbound/desktop/connector",
  "apps/engine/modules/computer/inbound/rpc/connector",
  ...["workspace", "mutation", "process"].map(
    (name) => `apps/engine/modules/computer/inbound/peers/${name}`,
  ),
  ...[
    "authority",
    "browse",
    "connector",
    "execution",
    "fence",
    "mutation",
    "process",
    "workspace",
  ].map((name) => `apps/engine/modules/computer/app/services/${name}`),
  ...["authority", "connector", "fence", "folder", "mutation", "process"].map(
    (name) => `apps/engine/modules/computer/domain/${name}`,
  ),
  "apps/engine/modules/task/inbound/desktop/delegation",
  "apps/engine/modules/task/inbound/rpc/selection",
  "apps/engine/modules/task/domain/task",
  "apps/engine/modules/task/app/services/handoff",
  "apps/engine/modules/task/app/services/profile",
  "apps/engine/modules/task/app/ports/capability",
  "apps/engine/modules/task/inbound/peers/control",
  "apps/engine/modules/task/inbound/peers/thread",
];
const files = [
  ...goFolders.flatMap((folder) =>
    readdirSync(new URL(`${folder}/`, root))
      .filter((name) => name.endsWith(".go") && !name.endsWith("_test.go"))
      .map((name) => `${folder}/${name}`),
  ),
  ...["computer/verification", "errors", "frame"].map(
    (name) => `apps/desktop/bridge/${name}.ts`,
  ),
  ...[
    "answer/status",
    "engine/change",
    "engine/computer",
    "engine/connector",
    "engine/handoff",
    "engine/process",
    "engine/selected",
  ].map((name) => `apps/desktop/mcp/${name}.ts`),
  ...["call", "tools"].flatMap((folder) =>
    readdirSync(new URL(`apps/desktop/mcp/${folder}/`, root))
      .filter((name) => name.endsWith(".ts") && !name.endsWith(".test.ts"))
      .map((name) => `apps/desktop/mcp/${folder}/${name}`),
  ),
];
const written =
  /["']((?:AUTHORITY|BACKEND|CAPABILITY|COMPUTER|CONNECTOR|OWNER|PROCESS|SETTINGS|TASK|WORKSPACE)_[A-Z0-9_]*[A-Z0-9]|(?:backend|capability|computer|connector|crossed|duplicate|handler|handshake|invalid|owner|request|reserved|response|selected|uncorrelated|wrong|oversized)_[a-z0-9_]*[a-z0-9]|backpressure)["']/gu;

// Every code, under the step its answer must say and a tool that can answer it.
// A code that is new in the sources belongs in a row here, with a text in
// answers.ts unless its status alone says the next step.
const rows: readonly (readonly [string, string, string])[] = [
  [
    "computer_workspace_read",
    "Setup → Connect this Mac",
    "COMPUTER_MCP_STOPPING AUTHORITY_EXPIRED",
  ],
  [
    "computer_workspace_read",
    "cancelled before it finished",
    "computer_mcp_aborted_before_dispatch computer_mcp_aborted_after_dispatch WORKSPACE_REQUEST_CANCELLED WORKSPACE_MUTATION_CANCELLED TASK_REQUEST_CANCELLED PROCESS_CANCELLED",
  ],
  [
    "computer_workspace_read",
    "Farol failed while handling this call",
    "computer_mcp_handler_failed owner_outcome_unknown",
  ],
  [
    "computer_workspace_list",
    "wait a few seconds",
    "backpressure handler_backpressure request_deadline_expired",
  ],
  [
    "computer_workspace_list",
    "Disconnect, then Connect",
    "connector_unavailable handshake_required backend_unavailable connector_closed connector_timeout connector_transport_closed connector_transport_ended connector_transport_failed connector_truncated_frame connector_protocol_violation connector_protocol_refused connector_already_used crossed_connector_ack invalid_connector_ack invalid_connector_hello invalid_backend_identity wrong_backend_identity crossed_response_id crossed_response_context invalid_connector_response uncorrelated_effect_response response_timeout computer_transport_failed COMPUTER_CONNECTOR_UNAVAILABLE",
  ],
  [
    "computer_workspace_list",
    "did not pass its check",
    "invalid_computer_result crossed_computer_response invalid_connector_mutation_response invalid_connector_process_response selected_codex_read_response_crossed selected_codex_read_response_invalid crossed_connector_verification invalid_connector_verification crossed_connector_status_check connector_mutation_result_crossed owner_output_invalid",
  ],
  ["computer_workspace_search", "ask for a smaller part", "owner_output_bound"],
  [
    "computer_workspace_list",
    "does not offer this: tell the owner",
    "capability_unavailable connector_method_unsupported",
  ],
  [
    "computer_workspace_list",
    "correct them",
    "invalid_computer_request invalid_computer_call invalid_connector_mutation_request invalid_connector_process_request invalid_bootstrap_request invalid_catalogue_request invalid_list_request invalid_read_request invalid_search_request invalid_ingress_request invalid_request invalid_request_frame oversized_request invalid_deadline duplicate_request_id reserved_request_id selected_codex_read_input_invalid invalid_connector_status_check_id COMPUTER_INVALID_REQUEST COMPUTER_PATH_INVALID COMPUTER_CONTRACT_INVALID WORKSPACE_INVALID_REQUEST PROCESS_INPUT_INVALID TASK_INPUT_INVALID TASK_RUNTIME_INPUT_INVALID TASK_INVALID",
  ],
  [
    "computer_workspace_read",
    "Call computer_workspace_catalogue",
    "AUTHORITY_OWNER_MISMATCH AUTHORITY_TASK_MISMATCH AUTHORITY_COMPUTER_MISMATCH AUTHORITY_INFLATION_DENIED COMPUTER_PARTICIPANT_NOT_FOUND COMPUTER_APPROVAL_NOT_FOUND COMPUTER_APPROVAL_INVALID COMPUTER_WORKSPACE_CONTEXT_CHANGED",
  ],
  [
    "computer_shell_start",
    "call computer_workspace_catalogue",
    "PROCESS_PREPARATION_POLICY_MISMATCH PROCESS_PREPARATION_AUTHORIZATION_CHANGED",
  ],
  [
    "computer_shell_start",
    "may no longer be approved (computer_workspace_catalogue",
    "PROCESS_PREPARATION_SCOPE_REFUSED",
  ],
  [
    "computer_shell_start",
    "every folder of this connection",
    "PROCESS_PREPARATION_WORKSPACE_STALE",
  ],
  [
    "computer_shell_start",
    "press Check access on each folder that has not passed",
    "PROCESS_PREPARATION_WORKSPACE_STALE",
  ],
  [
    "computer_workspace_read",
    "Access and Commands in Setup → Workspaces",
    "AUTHORITY_PATH_DENIED AUTHORITY_CAPABILITY_DENIED AUTHORITY_COMMAND_DENIED AUTHORITY_NETWORK_DENIED AUTHORITY_MUTATION_OWNERSHIP_DENIED",
  ],
  [
    "computer_workspace_write",
    "wait a moment",
    "AUTHORITY_CHANGE_IN_PROGRESS COMPUTER_CONNECTION_CHECK_BUSY",
  ],
  [
    "computer_workspace_write",
    "quit Farol and open it again",
    "AUTHORITY_STOP_UNFINISHED",
  ],
  [
    "computer_workspace_read",
    "ask the owner to restart Farol",
    "COMPUTER_AUTHORITY_STORE_UNAVAILABLE COMPUTER_APPROVAL_STORE_UNAVAILABLE COMPUTER_MUTATION_STORE_UNAVAILABLE COMPUTER_MUTATION_FINGERPRINT_FAILED SETTINGS_UNAVAILABLE COMPUTER_EXECUTION_FENCE_UNREADABLE COMPUTER_EXECUTION_FENCE_RELEASE_FAILED COMPUTER_EXECUTION_FENCE_ROOT_UNSAFE COMPUTER_FENCE_UNHELD",
  ],
  [
    "computer_workspace_read",
    "wait until",
    "COMPUTER_UPDATE_DRAIN_ACTIVE COMPUTER_SUMMARY_PHASE_ACTIVE",
  ],
  [
    "computer_workspace_edit",
    "Read it again",
    "WORKSPACE_EDIT_NO_MATCH WORKSPACE_MUTATION_CONFLICT",
  ],
  [
    "computer_workspace_edit",
    "until it occurs once",
    "WORKSPACE_EDIT_NOT_UNIQUE",
  ],
  ["computer_workspace_edit", "Merge them", "WORKSPACE_EDIT_OVERLAP"],
  [
    "computer_workspace_edit",
    "do not try again, tell the owner",
    "WORKSPACE_METADATA_NOT_KEPT",
  ],
  ["computer_workspace_read", "cannot use it", "WORKSPACE_NOT_TEXT"],
  ["computer_workspace_read", "List the folder", "WORKSPACE_NOT_FOUND"],
  ["computer_workspace_read", "List its folder", "WORKSPACE_NOT_A_FILE"],
  [
    "computer_workspace_read",
    "pass offset and length",
    "WORKSPACE_FILE_TOO_LARGE",
  ],
  [
    "computer_workspace_read",
    "Use another path, or ask the owner",
    "WORKSPACE_PATH_REFUSED",
  ],
  [
    "computer_workspace_read",
    "check it in Setup → Workspaces",
    "WORKSPACE_ROOT_CHANGED",
  ],
  [
    "computer_workspace_read",
    "call again",
    "WORKSPACE_RACE_DETECTED COMPUTER_INSTRUCTIONS_CHANGED",
  ],
  [
    "computer_workspace_search",
    "Search a smaller folder",
    "WORKSPACE_SEARCH_TIMEOUT",
  ],
  ["computer_workspace_read", "ask the owner", "WORKSPACE_POLICY_TOO_LARGE"],
  [
    "computer_workspace_read",
    "tell the owner",
    "WORKSPACE_HELPER_FAILED WORKSPACE_HELPER_UNTRUSTED WORKSPACE_INTERPRETER_UNTRUSTED COMPUTER_WORKSPACE_CATALOGUE_INVALID",
  ],
  [
    "computer_workspace_bootstrap",
    "with computer_workspace_read",
    "COMPUTER_INSTRUCTION_BYTE_LIMIT COMPUTER_INSTRUCTION_DEPTH_LIMIT",
  ],
  [
    "computer_mutation_read",
    "with computer_mutation_read in a moment",
    "COMPUTER_MUTATION_IN_PROGRESS",
  ],
  [
    "computer_workspace_write",
    "busy with a change: wait a moment",
    "COMPUTER_MUTATION_IN_PROGRESS",
  ],
  [
    "computer_workspace_write",
    "before you change anything",
    "COMPUTER_MUTATION_OPERATION_CONFLICT",
  ],
  [
    "computer_mutation_read",
    "read the file before you send it again",
    "COMPUTER_MUTATION_OPERATION_NOT_FOUND",
  ],
  [
    "computer_shell_start",
    "tell the owner",
    "PROCESS_NATIVE_REFUSED PROCESS_NATIVE_UNAVAILABLE PROCESS_FILESYSTEM_UNSUPPORTED",
  ],
  [
    "computer_shell_start",
    "ask the owner",
    "PROCESS_UNAVAILABLE PROCESS_ADMISSION_UNAVAILABLE PROCESS_PREPARATION_PENDING PROCESS_PREPARATION_DEADLINE PROCESS_START_PENDING PROCESS_NOT_PREPARED PROCESS_PREPARATION_SCOPE_REFUSED",
  ],
  [
    "computer_shell_start",
    "workspace and relativeCwd are still there",
    "PROCESS_PREPARATION_UNAVAILABLE",
  ],
  [
    "computer_shell_start",
    "read that one before you start anything",
    "PROCESS_INVOCATION_CONFLICT PROCESS_INVOCATION_MISMATCH PROCESS_OPERATION_MISMATCH",
  ],
  [
    "computer_shell_read",
    "use the pair computer_shell_start returned",
    "PROCESS_HANDLE_MISMATCH",
  ],
  [
    "computer_shell_cancel",
    "it can be read, not cancelled",
    "PROCESS_CONTROL_LIFETIME_MISMATCH",
  ],
  ["computer_shell_cancel", "already ended", "PROCESS_ALREADY_EXITED"],
  [
    "computer_shell_read",
    "do not start it again to find out",
    "PROCESS_RESULT_UNAVAILABLE",
  ],
  ["coding_task_status", "call coding_task_list", "TASK_NOT_FOUND"],
  [
    "coding_task_create",
    "with coding_task_operation_read",
    "TASK_OPERATION_CONFLICT TASK_OPERATION_IN_PROGRESS",
  ],
  ["coding_task_create", "coding_task_list", "TASK_PROJECT_BUSY"],
  ["coding_task_create", "call coding_project_list", "TASK_REVISION_CHANGED"],
  [
    "coding_task_message",
    "read coding_task_status",
    "TASK_STATE_REFUSED TASK_DISPATCH_CHANGED TASK_IDENTITY_MISMATCH TASK_RUNTIME_IDENTITY_MISMATCH",
  ],
  [
    "coding_task_message",
    "do only what capabilities names",
    "TASK_CAPABILITY_UNAVAILABLE TASK_RUNTIME_CAPABILITY_UNAVAILABLE",
  ],
  [
    "coding_task_list",
    "ask the owner",
    "TASK_UNAVAILABLE TASK_RUNTIME_UNAVAILABLE TASK_RUNTIME_OWNER_UNAVAILABLE TASK_RUNTIME_AUTHORITY_UNAVAILABLE TASK_RUNTIME_PROVIDER_UNAVAILABLE TASK_RUNTIME_RESERVATION_UNAVAILABLE TASK_RUNTIME_COMPUTER_PROCESS_UNAVAILABLE TASK_RUNTIME_CODEX_ADAPTER_UNAVAILABLE TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE TASK_RUNTIME_CLAUDE_SELECTION_UNAVAILABLE",
  ],
  [
    "codex_selected_thread_read",
    "ask the owner",
    "selected_codex_read_unavailable selected_codex_read_selection_invalid",
  ],
  [
    "computer_connection_status",
    "Setup → Add to ChatGPT",
    "COMPUTER_CONNECTION_CHECK_REFUSED COMPUTER_CONNECTION_CHECK_SEND_UNRECORDED",
  ],
  [
    "farol_connector_verify",
    "not the current challenge",
    "CONNECTOR_VERIFICATION_CHALLENGE_MISMATCH",
  ],
];

// Told by the status alone: what an effect or a read with this status leaves to
// do says it all, or the code is the owner's and no tool answers it.
const byStatus =
  "COMPUTER_CONNECTION_CHECK_OUTCOME_UNKNOWN COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED PROCESS_CANCEL_UNKNOWN PROCESS_OBSERVATION_UNKNOWN PROCESS_OUTCOME_UNKNOWN PROCESS_PREPARATION_UNKNOWN PROCESS_RESERVATION_UNKNOWN TASK_NOT_SENT TASK_OBSERVATION_UNKNOWN TASK_OUTCOME_NEVER_KNOWN TASK_OUTCOME_UNKNOWN TASK_PROVIDER_REPORTED TASK_RUNTIME_OUTCOME_UNKNOWN TASK_TURN_NOT_STARTED WORKSPACE_MUTATION_OUTCOME_UNKNOWN " +
  // Retention, the owner's folder commands, snapshots and the connector's life.
  "PROCESS_CANCEL_PENDING PROCESS_COMPLETION_PENDING PROCESS_COMPLETION_UNAVAILABLE PROCESS_PUBLICATION_PENDING PROCESS_RESULT_ATTEMPT_CONSUMED PROCESS_RESULT_NOT_TERMINAL PROCESS_RESULT_WINDOW_LIMIT " +
  "CONNECTOR_ALREADY_RUNNING CONNECTOR_APP_TARGET_REQUIRED CONNECTOR_APP_VERIFICATION_NOT_READY CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN CONNECTOR_APP_VERIFICATION_STATE_CHANGED CONNECTOR_CONFIGURE_FAILED CONNECTOR_CREDENTIAL_MISSING CONNECTOR_CREDENTIAL_REQUIRED CONNECTOR_CREDENTIAL_STORE_FAILED CONNECTOR_DOCTOR_FAILED CONNECTOR_RECOVERY_AUTHORITY_UNAVAILABLE CONNECTOR_RECOVERY_PENDING_OPERATION CONNECTOR_RECOVERY_UNAVAILABLE CONNECTOR_RUNTIME_OUTCOME_UNKNOWN CONNECTOR_RUNTIME_UNREACHABLE CONNECTOR_START_FAILED CONNECTOR_STOPPED_BY_OWNER CONNECTOR_STOP_REQUIRED CONNECTOR_STOP_UNCONFIRMED CONNECTOR_TUNNEL_EXITED CONNECTOR_UPDATE_DRAINED CONNECTOR_WORKSPACE_LIMIT CONNECTOR_WORKSPACE_REQUIRED SETTINGS_CHANGE_NOT_SAVED SETTINGS_INPUT_INVALID SETTINGS_WRITE_FAILED " +
  "WORKSPACE_CHANGED_DURING_SNAPSHOT WORKSPACE_COMMAND_APPROVAL_REQUIRED WORKSPACE_COMMAND_CANCELLED WORKSPACE_COMMAND_EXECUTABLE_UNTRUSTED WORKSPACE_COMMAND_FAILED WORKSPACE_COMMAND_OUTPUT_TOO_LARGE WORKSPACE_COMMAND_SANDBOX_UNAVAILABLE WORKSPACE_COMMAND_TIMEOUT WORKSPACE_COMMAND_UNAVAILABLE WORKSPACE_COMMAND_UNSUPPORTED WORKSPACE_FILE_PICKER_CANCELLED WORKSPACE_FILE_SELECTION_INVALID WORKSPACE_GIT_ALTERNATES_UNSUPPORTED WORKSPACE_GIT_HEAD_UNBORN WORKSPACE_GIT_METADATA_NOT_APPROVED WORKSPACE_INDEX_CHANGED_DURING_SNAPSHOT WORKSPACE_MUTATION_BINDING_MISMATCH WORKSPACE_MUTATION_FAILED WORKSPACE_MUTATION_IN_PROGRESS WORKSPACE_MUTATION_NOT_ADMITTED WORKSPACE_MUTATION_NOT_PENDING WORKSPACE_MUTATION_PREVIEW_EXPIRED WORKSPACE_MUTATION_PREVIEW_NOT_FOUND WORKSPACE_MUTATION_RESULT_PENDING WORKSPACE_MUTATION_STATE_INVALID WORKSPACE_MUTATION_TERMINAL_IMMUTABLE WORKSPACE_NOT_GIT_REPOSITORY WORKSPACE_PATH_EXCLUDED WORKSPACE_PICKER_CANCELLED WORKSPACE_READ_FAILED WORKSPACE_SELECTION_INVALID WORKSPACE_SNAPSHOT_CLONE_UNSUPPORTED WORKSPACE_SNAPSHOT_CROSS_VOLUME WORKSPACE_SNAPSHOT_TOO_LARGE WORKSPACE_TRACKED_LIST_TOO_LARGE WORKSPACE_TRACKED_PATH_UNSUPPORTED WORKSPACE_VERIFICATION_FAILED WORKSPACE_VERIFICATION_REQUIRED WORKSPACE_WRITE_APPROVAL_REQUIRED " +
  "connector_close_unconfirmed connector_health_expired connector_host_unavailable connector_launch_unconfirmed connector_mutation_boundary connector_mutation_capabilities_invalid connector_mutation_unsettled connector_open_refused_before_publication connector_open_unconfirmed connector_operation_id_forbidden connector_operation_id_required connector_original_stop_absent connector_polling_expired connector_process_capabilities_invalid connector_recovery_unavailable connector_verification_unavailable duplicate_operation_id invalid_connector_endpoint invalid_connector_mutation_binding invalid_connector_open invalid_connector_process_binding owner_stop " +
  // Words of this shape that are no code.
  "computer_json_bound invalid_computer_json invalid_computer_list invalid_computer_search invalid_utf8";

const codes = [
  ...rows.flatMap(([, , listed]) => listed.split(" ")),
  ...byStatus.split(" "),
];
const tools = Object.keys(toolKinds);
const statuses = ["refused", "unavailable", "unsupported", "unknown"];
const effects = tools.filter((tool) => toolKinds[tool] !== "read");
const reads = tools.filter((tool) => toolKinds[tool] === "read");

it.each([
  ["cwd_fence", "this relativeCwd"],
  ["workspace_root_identity", "moved or replaced"],
  ["confinement_policy", "macOS did not let the command run"],
])("says what %s refused a command for", (reason, said) => {
  expect(
    explainFailure(
      "computer_shell_start",
      "refused",
      "PROCESS_NATIVE_REFUSED",
      {
        reason,
      },
    ),
  ).toContain(said);
});

it("holds every code that a tool can answer with", () => {
  const found = new Set(
    files.flatMap((path) =>
      [...source(path).matchAll(written)].map((match) => match[1]!),
    ),
  );
  const held = new Set([...codes, ...tools]);
  expect([...found].filter((code) => !held.has(code))).toEqual([]);
});

it("holds every tool that is offered", () => {
  const offered = files
    .filter((path) => path.startsWith("apps/desktop/mcp/tools/"))
    .flatMap((path) => [
      ...source(path).matchAll(/registerTool\(\s*"([a-z_]+)"/gu),
    ])
    .map((match) => match[1]!);
  expect(offered.sort()).toEqual([...tools].sort());
});

it.each(rows)("%s answers with the step %s", (tool, step, listed) => {
  for (const code of listed.split(" "))
    expect(explainFailure(tool, "refused", code), code).toContain(step);
});

const each = (
  subjects: readonly string[],
  check: (text: string, tool: string, status: string, code: string) => void,
) => {
  for (const tool of subjects)
    for (const status of statuses)
      for (const code of [...codes, "A_CODE_NOBODY_WROTE"])
        check(explainFailure(tool, status, code), tool, status, code);
};

const recordFirst = [
  "COMPUTER_MUTATION_OPERATION_CONFLICT",
  "TASK_OPERATION_IN_PROGRESS",
];

it("says after every refused effect that this call did nothing", () => {
  each(effects, (text, tool, status, code) => {
    if (status === "unknown") return;
    const at = `${tool} ${status} ${code}`;
    // Where a record under this ID may say otherwise, reading it is the step.
    if (recordFirst.includes(code)) expect(text, at).toMatch(/_read/u);
    else
      expect(text, at).toMatch(
        /(?:changed|started|cancelled|verified) nothing|did not/u,
      );
  });
});

it("never invites a repeat of an effect whose outcome is not known", () => {
  each(effects, (text, tool, status, code) => {
    if (status !== "unknown") return;
    const at = `${tool} ${code}`;
    expect(text, at).toMatch(/do not (?:send|start) it again/u);
    expect(text, at).not.toMatch(/is safe|A new (?:attempt|request) needs/u);
  });
});

it("never stops the safe repeat of a read that got no result", () => {
  each(reads, (text, tool, status, code) => {
    if (status !== "unknown" && status !== "unavailable") return;
    if (tool === "computer_mutation_read" && !text.includes("is safe")) return;
    const at = `${tool} ${status} ${code}`;
    expect(text, at).toContain("calling it again is safe");
    expect(text, at).not.toMatch(/do not (?:repeat|call)/u);
  });
});

it("never says to do an effect again after a read-back that is unknown", () => {
  const back = [
    ["computer_mutation_read", "Do not send that change again"],
    ["computer_shell_read", "Do not start that command again"],
    ["coding_task_operation_read", "Do not send that request again"],
  ] as const;
  for (const [tool, sentence] of back)
    each([tool], (text, _tool, status, code) => {
      if (status === "unknown") expect(text, code).toContain(sentence);
    });
});

it("never offers a new attempt where it says not to try again", () => {
  each(tools, (text, tool, status, code) => {
    if (!/do not try again|Do not work around it/u.test(text)) return;
    expect(text, `${tool} ${status} ${code}`).not.toMatch(
      /A new (?:attempt|request) needs/u,
    );
  });
});

it("answers every tool, status and code, without a path or an ID", () => {
  each(tools, (text, tool, status, code) => {
    const at = `${tool} ${status} ${code}`;
    expect(text.length, at).toBeGreaterThan(20);
    expect(text.length, at).toBeLessThan(520);
    expect(text, at).not.toMatch(
      /[0-9a-f]{8}-[0-9a-f]{4}|\bt-[0-9a-f]{24}|(?:^|\s)\/\w/u,
    );
  });
});

// The sentence each status gives by itself, which is all a code without its own
// text says.
it.each([
  [
    "computer_workspace_write",
    "refused",
    "This call changed nothing. A new attempt needs a new operationId.",
  ],
  [
    "computer_workspace_write",
    "unknown",
    "The change may have been made: do not send it again. Read it with computer_mutation_read first.",
  ],
  [
    "computer_shell_start",
    "unknown",
    "The command may have started: do not start it again, with this operationId or a new one. No handle came back to read it by, so check what it would have changed, or ask the owner.",
  ],
  [
    "computer_shell_cancel",
    "refused",
    "This call cancelled nothing. Read the command with computer_shell_read for how it stands.",
  ],
  [
    "computer_shell_cancel",
    "unknown",
    "The cancel may or may not have reached the command: do not send it again. Read the command with computer_shell_read.",
  ],
  [
    "coding_task_create",
    "unavailable",
    "This call did not do what was asked. A new request needs a new operationId.",
  ],
  [
    "coding_task_create",
    "unknown",
    "The request may have reached the provider: do not send it again under a new operationId. Read it with coding_task_operation_read and this one.",
  ],
  [
    "coding_task_stop",
    "refused",
    "This call did not stop the turn. Read coding_task_status before any other request. A new request needs a new operationId.",
  ],
  [
    "farol_connector_verify",
    "refused",
    "This call verified nothing: do not send it again. The owner can run the check again in Setup → Add to ChatGPT.",
  ],
  [
    "farol_connector_verify",
    "unknown",
    "The check may have been recorded: do not send it again. Call computer_connection_status to see what stands.",
  ],
  [
    "computer_workspace_read",
    "refused",
    "Farol refused this read: do not repeat it as it is, tell the owner the code.",
  ],
  [
    "computer_workspace_read",
    "unavailable",
    "Nothing was read or changed: calling it again is safe.",
  ],
  [
    "computer_workspace_read",
    "unknown",
    "No result came back. This read changes nothing: calling it again is safe.",
  ],
  [
    "computer_mutation_read",
    "unavailable",
    "This says nothing about whether that change was made. Nothing was read or changed: calling it again is safe.",
  ],
  [
    "computer_shell_read",
    "unknown",
    "This says nothing about what the command did. No result came back. This read changes nothing: calling it again is safe. Do not start that command again, with this operationId or a new one.",
  ],
  [
    "coding_task_operation_read",
    "unknown",
    "This says nothing about what became of that request. No result came back. This read changes nothing: calling it again is safe. Do not send that request again under a new operationId.",
  ],
  [
    "computer_connection_status",
    "unknown",
    "No result came back. The owner's connection check may have been counted; calling it again is safe.",
  ],
  [
    "computer_connection_status",
    "unavailable",
    "No result came back. The owner's connection check may have been counted; calling it again is safe.",
  ],
])("says for %s %s", (tool, status, text) => {
  expect(explainFailure(tool, status, "A_CODE_NOBODY_WROTE")).toBe(text);
});

it("reads a recorded change back as not made, or as not known", () => {
  const recorded = { recorded: true };
  expect(
    explainFailure(
      "computer_mutation_read",
      "refused",
      "WORKSPACE_EDIT_OVERLAP",
      recorded,
    ),
  ).toBe(
    "That change was not made. Two edits cover the same text. Merge them. A new attempt needs a new operationId.",
  );
  expect(
    explainFailure(
      "computer_mutation_read",
      "unknown",
      "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
      recorded,
    ),
  ).toBe(
    "Farol does not know whether that change was made: do not send it again. Read the file and compare.",
  );
});

it("gives the caller's page the sentences the tools say", () => {
  const page = source("docs/reference/tool-answers.md");
  for (const tool of effects)
    for (const status of ["refused", "unknown"]) {
      const sentence = explainFailure(tool, status, "A_CODE_NOBODY_WROTE");
      expect(page, `${tool} ${status}`).toContain(
        sentence.replace(/ A new (?:attempt|request) needs.*$/u, ""),
      );
    }
  for (const sentence of Object.values(before))
    expect(page).toContain(sentence);
});
