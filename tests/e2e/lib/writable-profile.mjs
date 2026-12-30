import assert from "node:assert/strict";

const syntheticTaskPolicy = Object.freeze({
  defaultHarness: "browser",
  harnesses: {
    browser: {
      defaultModel: "chatgpt",
      models: {
        chatgpt: { model: "controlled-model", defaultEffort: "low" },
      },
    },
  },
});

// Start on Home with no computer, workspace or account grants.
export function writableSettings(computerId) {
  assert.match(computerId, /^[a-f0-9-]{36}$/u);
  const readiness = (needsAction) => ({
    visited: false,
    skipped: false,
    configured: false,
    reachable: "unknown",
    verified: null,
    needsAction,
    unavailable: null,
    outcomeUnknown: false,
  });
  // The connection keeps no check of its own.
  const connectReadiness = (needsAction) => {
    const { verified: _, ...value } = readiness(needsAction);
    return value;
  };
  return {
    schema: 1,
    revision: 1,
    general: {
      openAtLaunch: "home",
      sidebarDefault: "full",
      activityDetail: "summary",
    },
    tasks: structuredClone(syntheticTaskPolicy),
    computer: {
      computerId,
      generation: 1,
      name: "This Mac",
      commands: "none",
      workspaces: [],
      pendingEdit: null,
    },
    nativeHosts: { generation: 1, codex: null, taskRoute: null },
    connectors: {
      secureMcp: {
        generation: 1,
        profile: "farol",
        tunnelId: null,
        tunnelClient: null,
        credential: "missing",
        runtime: null,
        confirmed: null,
      },
    },
    setup: {
      journey: { currentStep: "chatgpt", dismissed: true },
      chatgpt: readiness("Sign in to the isolated Farol browser."),
      computer: readiness("Add a read-only workspace."),
      connect: connectReadiness("Configure the Next-only Computer connection."),
      hosts: readiness("Review one scoped native host integration."),
      verify: readiness("Run each configured capability check."),
    },
  };
}

export function quitReceiptWitness(quit, marker, cleanup) {
  assert.equal(cleanup.closeRequested, true);
  assert.equal(cleanup.exitObserved, true, "CHAT_QUIT_TERMINAL_UNKNOWN");
  assert.equal(cleanup.exitCode, 0);
  assert.equal(cleanup.signal, null);
  assert.equal(quit.schema, 1);
  assert.equal(new Date(quit.at).toISOString(), quit.at);
  assert.ok(Date.parse(quit.at) >= Date.parse(marker.startedAt));
  if (quit.drained === true) {
    assert.deepEqual(quit.unconfirmed, []);
    return "confirmed-clean-quit";
  }
  assert.equal(quit.drained, false);
  assert.deepEqual(
    quit.unconfirmed,
    ["go-core"],
    "CHAT_QUIT_OTHER_UNCONFIRMED",
  );
  return "quit-go-core-unconfirmed";
}
