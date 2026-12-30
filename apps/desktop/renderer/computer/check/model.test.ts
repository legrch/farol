import { published } from "../../../../../tests/fixtures/steps";
import { describe, expect, it } from "vitest";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  buildId,
  readySettings,
} from "../../../../../tests/renderer/setup-fixture";
import { checkPage, selectedAppName } from "./model";

const settings = (dismissed = false, confirmed = false) => {
  const value = readySettings(confirmed);
  value.setup.journey.dismissed = dismissed;
  return value;
};
const snapshot = (value = settings(), change = {}) =>
  ({
    environment: "preview",
    status: "current",
    runtime: "ready",
    buildId,
    destination: { area: "setup", setupStep: "attachment" },
    evidence: null,
    activity: [],
    connectionRuntime: "running",

    intents: {},
    configuration: published(value),
    ...change,
  }) as unknown as WindowSnapshot;

function page(
  change: Partial<Parameters<typeof checkPage>[0]> & {
    dismissed?: boolean;
    confirmed?: boolean;
  } = {},
) {
  const value = settings(change.dismissed, change.confirmed);
  return checkPage({
    snapshot: snapshot(value),
    settings: value,
    local: [],
    appName: selectedAppName("preview", value.connectors.secureMcp),
    allowed: () => true,
    ...change,
  });
}

describe("the app's page", () => {
  it("shows the saved setup once it is finished, and not under an edited name", () => {
    expect(page({ dismissed: true }).heading).toBe("Connection test");
    const edited = page({ dismissed: true, appName: "Another" });
    expect(edited.heading).toBe("2. Check the connection");
    expect(edited.app.offerSave).toBe(true);
  });

  it("asks for one message until ChatGPT has called", () => {
    expect(page().hint).toBe(
      "Send one test message. Farol marks the app as connected when ChatGPT answers through it.",
    );
    expect(page().confirmed).toBe(false);
    expect(page().passed).toBeNull();
    expect(page({ confirmed: true }).confirmed).toBe(true);
  });

  it("holds the test for an invalid name and a refused command", () => {
    for (const change of [{ appName: "-bad" }, { allowed: () => false }])
      expect(page({ dismissed: true, ...change }).held).toBe(true);
    expect(page({ dismissed: true }).held).toBe(false);
  });

  it("names the app after the environment until one is chosen", () => {
    const connector = settings().connectors.secureMcp;
    connector.chatgptApp = null;
    expect(selectedAppName("dev", connector)).toBe("Farol Dev");
    expect(selectedAppName("owner-preview", connector)).toBe("Farol Preview");
    expect(selectedAppName("preview", connector)).toBe("Farol");
  });
});
