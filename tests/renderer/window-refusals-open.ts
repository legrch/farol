// What window-refusals.test.tsx finds open. A new hole fails it, and so does a
// closed one: take the line out with the fix.

// "what | page | command" and the codes: "*" every code of the command, "* but"
// every code except these.
// success: the setup step still reads Ready to continue above the refusal it
// shows (src/ui/renderer/setup-gate.ts decides that). general: a sentence is
// written for the code and the page says the general one. Those left are codes
// main has no path to answer that command with (a refused write on a command
// that writes nothing, a connect's code on a ping or a discovery): neither Go's
// vocabulary nor the reply type says so, so no list narrows them.
// chatgpt.present-browser is the ChatGPT button: its refusal is said on the
// ChatGPT page, and the page it was pressed on says nothing on the way back.
export const openHoles: Record<string, string> = {
  "general | activity | computer.observe-workspace-edit":
    "AUTHORITY_STOP_UNFINISHED SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED WORKSPACE_LIMIT_REACHED WORKSPACE_NOT_FOUND WORKSPACE_PATH_REFUSED",
  "general | activity | support.export":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | chatgpt | chatgpt.ack-deep-test":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | chatgpt | chatgpt.deep-test-status":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | chatgpt | connector.test-connection":
    "CONNECTOR_CREDENTIAL_STORE_FAILED CONNECTOR_POLLING_EXPIRED SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | connection-tests | chatgpt.ack-deep-test":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | connection-tests | chatgpt.deep-test-status":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | connection-tests | connector.test-connection":
    "CONNECTOR_CREDENTIAL_STORE_FAILED CONNECTOR_POLLING_EXPIRED SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | deep-test | chatgpt.ack-deep-test":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | deep-test | chatgpt.deep-test-status":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | deep-test | connector.test-connection":
    "CONNECTOR_CREDENTIAL_STORE_FAILED CONNECTOR_POLLING_EXPIRED SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | settings/general | support.export":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | setup/attachment | onboarding.open-help":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | setup/connection | chatgpt.present-browser":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | setup/connection | connector.discover-client":
    "CONNECTOR_CREDENTIAL_STORE_FAILED CONNECTOR_POLLING_EXPIRED",
  "general | setup/connection | onboarding.open-help":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | setup/folders | onboarding.open-help":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | setup/overview | chatgpt.present-browser":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | setup/overview | onboarding.open-help":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | setup/signin | chatgpt.open-browser":
    "AUTHORITY_CHANGE_IN_PROGRESS AUTHORITY_STOP_UNFINISHED",
  "general | setup/signin | onboarding.open-help":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "general | unresolved-actions | computer.observe-workspace-edit":
    "AUTHORITY_STOP_UNFINISHED SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED WORKSPACE_LIMIT_REACHED WORKSPACE_NOT_FOUND WORKSPACE_PATH_REFUSED",
  "general | unresolved-actions | support.export":
    "SETTINGS_CHANGE_NOT_SAVED SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
  "silent | activity | chatgpt.present-browser": "* but SETTINGS_WRITE_FAILED",
  "silent | home | chatgpt.present-browser": "* but SETTINGS_WRITE_FAILED",
  "silent | settings/general | chatgpt.present-browser": "*",
  "silent | setup/attachment | chatgpt.present-browser":
    "* but SETTINGS_WRITE_FAILED",
  "silent | setup/folders | chatgpt.present-browser":
    "* but SETTINGS_WRITE_FAILED",
  "silent | setup/signin | chatgpt.present-browser":
    "* but SETTINGS_WRITE_FAILED",
  "silent | unresolved-actions | chatgpt.present-browser":
    "* but SETTINGS_WRITE_FAILED",
  "silent | update-recovery | chatgpt.present-browser":
    "* but SETTINGS_WRITE_FAILED",
  "success | setup/connection | chatgpt.present-browser":
    "* but SETTINGS_WRITE_FAILED",
  "success | setup/connection | connector.save-and-connect":
    "* but CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_RUNTIME_OUTCOME_UNKNOWN CONNECTOR_SETUP_STEP_UNCONFIRMED CONNECTOR_STOP_UNCONFIRMED SETTINGS_WRITE_FAILED",
  "success | setup/connection | connector.stop":
    "* but CONNECTION_CHECK_OUTCOME_UNKNOWN CONNECTION_CHECK_UNCONFIRMED CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_RUNTIME_OUTCOME_UNKNOWN CONNECTOR_SETUP_STEP_UNCONFIRMED CONNECTOR_STOP_UNCONFIRMED SETTINGS_WRITE_FAILED",
  "success | setup/folders | chatgpt.present-browser":
    "* but SETTINGS_WRITE_FAILED",
  "success | setup/folders | computer.add-workspace":
    "* but CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_STOP_UNCONFIRMED SETTINGS_WRITE_FAILED WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  "success | setup/folders | computer.choose-workspace":
    "* but CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_STOP_UNCONFIRMED SETTINGS_WRITE_FAILED WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  "success | setup/folders | computer.remove-workspace":
    "* but CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_STOP_UNCONFIRMED SETTINGS_WRITE_FAILED WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  "success | setup/folders | computer.update-access":
    "* but CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_STOP_UNCONFIRMED SETTINGS_WRITE_FAILED WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  "success | setup/folders | computer.update-file-policy":
    "* but CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_STOP_UNCONFIRMED SETTINGS_WRITE_FAILED WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  "success | setup/folders | connector.stop":
    "* but CONNECTION_CHECK_OUTCOME_UNKNOWN CONNECTION_CHECK_UNCONFIRMED CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_RUNTIME_OUTCOME_UNKNOWN CONNECTOR_SETUP_STEP_UNCONFIRMED CONNECTOR_STOP_UNCONFIRMED SETTINGS_WRITE_FAILED",
};

// Commands nothing here sends: nothing is shown to be judged for them.
export const unsent: string[] = [
  // No control of the window sends these.
  "chatgpt.cancel-attachment-task",
  "chatgpt.prepare-attachment-task",
  "chatgpt.reset-conversation",
  "chatgpt.submit-attachment-task",
  "chatgpt.toggle-sidebar",
  "chatgpt.verification-return",
  "computer.apply-workspace-edit",
  "computer.cancel-workspace-edit",
  "computer.list-workspace",
  "computer.prepare-workspace-edit",
  "computer.rename",
  "computer.run-git-head",
  "computer.run-git-status",
  "computer.search-workspace",
  "computer.update-exclusions",
  "connector.configure",
  "connector.select-client",
  "connector.select-discovered-client",
  "general.update",
  "host.clear-codex-tasks",
  "host.configure-codex-tasks",
  "host.discover-codex",
  "host.refresh-codex-task-models",
  "host.remove-codex",
  "host.run-codex-agent-check",
  "host.run-codex-smoke",
  "host.run-route-b-check",
  "host.select-codex",
  "host.select-discovered-codex",
  "host.verify-codex",
  "model.apply",
  "model.preview",
  "model.rollback",
  "model.rotate-token",
  "model.status",
  // A control or a flow does, from a state these fixtures do not reach: the chat
  // conversations sheet, a sign-in observed by itself, a task's kept result, a
  // delivered edit, and later steps of the folder and attachment flows.
  "chatgpt.ack-readonly-conversation",
  "chatgpt.ack-task-result",
  "chatgpt.approve-readonly-account",
  "chatgpt.cancel-readonly-task",
  "chatgpt.follow-readonly-conversation",
  "chatgpt.inspect-chat-account",
  "chatgpt.inspect-readonly-account",
  "chatgpt.observe-readonly-conversation",
  "chatgpt.observe-sign-in",
  "chatgpt.prepare-readonly-task",
  "chatgpt.recover-task-result",
  "chatgpt.sign-in-return",
  "chatgpt.start-conversation",
  "chatgpt.submit-readonly-task",
  "computer.ack-workspace-edit",
  "computer.check-folder",
  "computer.update-commands",
  "computer.update-git-history",
  "connector.check-attachment",
  "connector.verify-separate-app",
  "setup.progress",
].sort();
