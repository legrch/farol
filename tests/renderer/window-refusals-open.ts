// What window-refusals.test.tsx finds open. A new hole fails it, and so does a
// closed one: take the line out with the fix.

// "what | page | command" and the codes: "*" every code of the command, "* but"
// every code except these.
// success: the setup step still reads Ready to continue above the refusal it
// shows (src/ui/renderer/setup-gate.ts decides that). general: a sentence is
// written for the code and the page says the general one.
// chatgpt.present-browser is the ChatGPT button: its refusal is said on the
// ChatGPT page, and the page it was pressed on says nothing on the way back.
export const openHoles: Record<string, string> = {
  "general | setup/attachment | connector.repair": "CONNECTOR_POLLING_EXPIRED",
  "silent | activity | chatgpt.present-browser": "* but SETTINGS_WRITE_FAILED",
  "silent | home | chatgpt.present-browser": "* but SETTINGS_WRITE_FAILED",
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
    "* but CONNECTION_CHECK_OUTCOME_UNKNOWN CONNECTION_CHECK_UNCONFIRMED CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_RUNTIME_OUTCOME_UNKNOWN CONNECTOR_SETUP_STEP_UNCONFIRMED CONNECTOR_STOP_UNCONFIRMED SETTINGS_SAVED_ACCESS_UNPROVEN SETTINGS_WRITE_FAILED",
  "success | setup/folders | chatgpt.present-browser":
    "* but SETTINGS_WRITE_FAILED",
  "success | setup/folders | computer.choose-workspace":
    "* but CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_STOP_UNCONFIRMED SETTINGS_SAVED_ACCESS_UNPROVEN SETTINGS_WRITE_FAILED WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  "success | setup/folders | computer.remove-workspace":
    "* but CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_STOP_UNCONFIRMED SETTINGS_SAVED_ACCESS_UNPROVEN SETTINGS_WRITE_FAILED WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  "success | setup/folders | computer.update-access":
    "* but CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_STOP_UNCONFIRMED SETTINGS_SAVED_ACCESS_UNPROVEN SETTINGS_WRITE_FAILED WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  "success | setup/folders | computer.update-file-policy":
    "* but CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_STOP_UNCONFIRMED SETTINGS_SAVED_ACCESS_UNPROVEN SETTINGS_WRITE_FAILED WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  "success | setup/folders | connector.stop":
    "* but CONNECTION_CHECK_OUTCOME_UNKNOWN CONNECTION_CHECK_UNCONFIRMED CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN CONNECTOR_EARLIER_CLIENT_ENDING CONNECTOR_RUNTIME_OUTCOME_UNKNOWN CONNECTOR_SETUP_STEP_UNCONFIRMED CONNECTOR_STOP_UNCONFIRMED SETTINGS_SAVED_ACCESS_UNPROVEN SETTINGS_WRITE_FAILED",
};

// Commands no single press, or press and confirmation, sends from these states:
// nothing is shown for them.
export const unsent: string[] = [
  "chatgpt.ack-deep-test",
  "chatgpt.ack-readonly-conversation",
  "chatgpt.ack-task-result",
  "chatgpt.approve-readonly-account",
  "chatgpt.cancel-attachment-task",
  "chatgpt.cancel-readonly-task",
  "chatgpt.follow-readonly-conversation",
  "chatgpt.inspect-chat-account",
  "chatgpt.inspect-readonly-account",
  "chatgpt.observe-readonly-conversation",
  "chatgpt.observe-sign-in",
  "chatgpt.open-browser",
  "chatgpt.prepare-attachment-task",
  "chatgpt.prepare-readonly-task",
  "chatgpt.recover-task-result",
  "chatgpt.reset-conversation",
  "chatgpt.sign-in-return",
  "chatgpt.start-conversation",
  "chatgpt.submit-attachment-task",
  "chatgpt.submit-readonly-task",
  "chatgpt.toggle-sidebar",
  "chatgpt.verification-return",
  "computer.ack-workspace-edit",
  "computer.add-workspace",
  "computer.apply-workspace-edit",
  "computer.cancel-workspace-edit",
  "computer.check-folder",
  "computer.list-workspace",
  "computer.observe-workspace-edit",
  "computer.prepare-workspace-edit",
  "computer.rename",
  "computer.run-git-head",
  "computer.run-git-status",
  "computer.search-workspace",
  "computer.update-commands",
  "computer.update-exclusions",
  "computer.update-git-history",
  "connector.check-attachment",
  "connector.check-health",
  "connector.configure",
  "connector.select-client",
  "connector.select-discovered-client",
  "connector.start",
  "connector.verify-separate-app",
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
  "setup.progress",
];
