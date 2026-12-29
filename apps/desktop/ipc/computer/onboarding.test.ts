import { describe, expect, it } from "vitest";
import { onboardingFacts } from "./onboarding";

import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../../../../tests/fixtures/guided-onboarding";

describe("onboarding snapshot projection", () => {
  it("does not trust ready runtime evidence after a connector or build changes", () => {
    const settings = guidedSettingsFixture();
    expect(onboardingFacts(settings, "f".repeat(64)).runtimeCurrent).toBe(
      false,
    );
    settings.connectors.secureMcp.generation += 1;
    expect(onboardingFacts(settings, fixtureBuildId).runtimeCurrent).toBe(
      false,
    );
  });
  it("a missing local dependency or credential never looks activated", () => {
    const settings = guidedSettingsFixture();
    settings.connectors.secureMcp.tunnelClient = null;
    expect(onboardingFacts(settings, fixtureBuildId).runtimeCurrent).toBe(
      false,
    );
    settings.connectors.secureMcp =
      guidedSettingsFixture().connectors.secureMcp;
    settings.connectors.secureMcp.credential = "missing";
    expect(onboardingFacts(settings, fixtureBuildId).runtimeCurrent).toBe(
      false,
    );
  });
  it("shows the app as confirmed with no runtime at all", () => {
    const settings = guidedSettingsFixture();
    const connector = settings.connectors.secureMcp;
    connector.runtime = null;
    connector.confirmed = {
      tunnelId: connector.tunnelId!,
      connectorGeneration: connector.generation,
      confirmedAt: "2026-07-22T00:00:00.000Z",
    };
    expect(onboardingFacts(settings, fixtureBuildId).confirmed).toBe(true);
  });
});
