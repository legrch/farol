import { describe, expect, it, vi } from "vitest";
import {
  externalConnectorChallengeAllowed,
  onboardingFacts,
  type OnboardingFacts,
} from "./onboarding";

import {
  fixtureBuildId,
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../../tests/fixtures/guided-onboarding";

const empty: OnboardingFacts = {
  available: true,
  chat: "not-configured",
  folder: "not-configured",
  hasFolder: false,
  authority: "build-a:1:workspace-a",
  connectionIdentity: "connector-a:1",
  verificationIdentity: null,
  client: false,
  tunnelId: null,
  credentialStored: false,
  runtime: "stopped",
  runtimeCurrent: false,
  attachmentCurrent: false,
  outcomeUnknown: false,
};
const prepared: OnboardingFacts = {
  ...empty,
  chat: "ready",
  folder: "ready",
  hasFolder: true,
};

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
});

describe("external connector challenge presentation", () => {
  const current = {
    ...prepared,
    runtime: "ready" as const,
    runtimeCurrent: true,
    verificationIdentity: "current-challenge",
  };
  it("offers only the current unused challenge", () => {
    expect(externalConnectorChallengeAllowed(current)).toBe(true);
    expect(
      externalConnectorChallengeAllowed({
        ...current,
        attachmentCurrent: true,
      }),
    ).toBe(false);
  });
  it("withholds stale or unknown challenges", () => {
    expect(
      externalConnectorChallengeAllowed({ ...current, runtimeCurrent: false }),
    ).toBe(false);
    expect(
      externalConnectorChallengeAllowed({ ...current, outcomeUnknown: true }),
    ).toBe(false);
    expect(
      externalConnectorChallengeAllowed({
        ...current,
        verificationIdentity: null,
      }),
    ).toBe(false);
  });
});
