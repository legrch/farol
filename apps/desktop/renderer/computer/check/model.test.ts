import { describe, expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { readySettings } from "../../../../../tests/renderer/setup-fixture";
import { canPrepareTest, checkPage, selectedAppName } from "./model";

const settings = (dismissed = false) => {
  const value = readySettings(false);
  value.setup.journey.dismissed = dismissed;
  return value;
};
const snapshot = (value = settings(), change = {}) =>
  ({
    environment: "preview",
    status: "current",
    runtime: "ready",
    buildId: "3".repeat(64),
    destination: { area: "setup", setupStep: "attachment" },
    evidence: null,
    activity: [],
    update: { phase: "idle" },
    intents: {},
    configuration: { status: "ready", settings: value },
    ...change,
  }) as unknown as WindowSnapshot;

function page(
  change: Partial<Parameters<typeof checkPage>[0]> & {
    dismissed?: boolean;
    pending?: boolean;
  } = {},
) {
  const value = settings(change.dismissed);
  if (change.pending) value.connectors.secureMcp.appVerificationPending = true;
  return checkPage({
    snapshot: snapshot(value),
    settings: value,
    local: [],
    appName: selectedAppName("preview", value.connectors.secureMcp),
    checking: false,
    refreshing: false,
    testing: false,
    result: null,
    separateAsked: () => false,
    allowed: () => true,
    ...change,
  });
}

describe("the check's page", () => {
  it("shows the saved setup once it is finished, and not under an edited name", () => {
    expect(page({ dismissed: true }).heading).toBe("Connection test");
    const edited = page({ dismissed: true, appName: "Another" });
    expect(edited.heading).toBe("2. Check the connection");
    expect(edited.app).toMatchObject({ nameChanged: true, offerSave: true });
  });

  it("disables the test for an invalid name, a test under way and a refused command", () => {
    for (const change of [
      { appName: "-bad" },
      { checking: true },
      { allowed: () => false },
    ])
      expect(page({ dismissed: true, ...change }).button.disabled).toBe(true);
    expect(page({ checking: true }).button.label).toBe("Testing in ChatGPT…");
    expect(page({ testing: true }).button.label).toBe("Testing in ChatGPT…");
  });

  it("waits for the confirmation of an unconfirmed test, but not while one runs", () => {
    const waiting = page({ pending: true });
    expect(waiting.confirmation.waiting).toBe(true);
    expect(waiting.below.kind).toBe("waiting");
    expect(waiting.button).toMatchObject({
      describedBy: "setup-test-blocked",
      title: "The earlier test has no confirmed outcome yet.",
    });
    expect(page({ pending: true, refreshing: true }).confirmation.waiting).toBe(
      true,
    );
    expect(page({ pending: true, checking: true }).confirmation.waiting).toBe(
      false,
    );
  });

  it("says a refused repair, and only that one", () => {
    const refused = (id: string) =>
      page({ result: { id, state: "refused", code: null } }).repair;
    expect(refused("settings:connector.repair:")).toBeTruthy();
    expect(refused("settings:connector.verify-app:")).toBeNull();
  });

  it("names the app after the environment until one is chosen", () => {
    const connector = settings().connectors.secureMcp;
    connector.chatgptApp = null;
    expect(selectedAppName("dev", connector)).toBe("Farol Dev");
    expect(selectedAppName("owner-preview", connector)).toBe("Farol Preview");
    expect(selectedAppName("preview", connector)).toBe("Farol");
  });

  it("prepares no test without settings", () => {
    expect(
      canPrepareTest(snapshot(settings(), { configuration: null }), []),
    ).toBe(false);
  });
});
