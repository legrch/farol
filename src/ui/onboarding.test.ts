import { describe, expect, it, vi } from "vitest";
import {
  externalConnectorChallengeAllowed,
  onboardingProgress,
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

describe("guided onboarding progress", () => {
          it("treats folder sharing as optional without claiming a connection", () => {
    expect(onboardingProgress(empty)).toEqual([
      false,
      true,
      false,
      false,
      false,
    ]);
    expect(onboardingProgress({ ...empty, chat: "action-required" })[0]).toBe(
      false,
    );
  });
  it("requires a running current tunnel, not just a saved key", () => {
    expect(
      onboardingProgress({
        ...prepared,
        client: true,
        tunnelId: "tunnel_test",
        credentialStored: true,
      })[2],
    ).toBe(false);
  });
  it("does not infer the ChatGPT app attachment from a running local tunnel", () => {
    const running = {
      ...prepared,
      runtime: "ready" as const,
      runtimeCurrent: true,
    };
    expect(onboardingProgress(running)).toEqual([
      true,
      true,
      true,
      false,
      false,
    ]);
    expect(onboardingProgress({ ...running, attachmentCurrent: true })).toEqual(
      [true, true, true, true, true],
    );
  });
  it("invalidates ready on folder or runtime drift and on unknown outcomes", () => {
    const ready = {
      ...prepared,
      runtime: "ready" as const,
      runtimeCurrent: true,
      attachmentCurrent: true,
    };
    expect(onboardingProgress({ ...ready, folder: "action-required" })[4]).toBe(
      false,
    );
    expect(onboardingProgress({ ...ready, runtimeCurrent: false })[4]).toBe(
      false,
    );
    expect(onboardingProgress({ ...ready, outcomeUnknown: true })[4]).toBe(
      false,
    );
  });
  it("does not require advanced Codex/Agent verification for basic onboarding", () => {
    expect(
      onboardingProgress({
        ...prepared,
        runtime: "ready",
        runtimeCurrent: true,
        attachmentCurrent: true,
      })[4],
    ).toBe(true);
  });
});

describe("onboarding snapshot projection", () => {
        it("keeps the optional folder choice complete across a build while connection proof expires", () => {
    const settings = guidedSettingsFixture();
    const progress = onboardingProgress(
      onboardingFacts(settings, "f".repeat(64)),
    );
    expect(progress[1]).toBe(true);
    expect(progress[2]).toBe(false);
  });
    it("uses actual settings without advanced host or Agent readiness", () => {
    expect(
      onboardingProgress(
        onboardingFacts(guidedSettingsFixture(), fixtureBuildId),
      ),
    ).toEqual([true, true, true, true, true]);
    expect(onboardingProgress(onboardingFacts(null, fixtureBuildId))).toEqual([
      false,
      false,
      false,
      false,
      false,
    ]);
  });
  it.each(["build", "computer", "connector", "tunnel", "workspace", "runtime"])(
    "rejects stale %s attachment evidence",
    (field) => {
      const settings = guidedSettingsFixture();
      const attachment = settings.connectors.secureMcp.attachment!;
      if (field === "build") attachment.buildId = "f".repeat(64);
      if (field === "computer") attachment.computerGeneration += 1;
      if (field === "connector") attachment.connectorGeneration += 1;
      if (field === "tunnel") attachment.tunnelId = "different_tunnel";
      if (field === "workspace")
        attachment.workspaceId = "00000000-0000-4000-8000-000000000099";
      if (field === "runtime") attachment.runtimeGeneration = "f".repeat(64);
      expect(onboardingFacts(settings, fixtureBuildId).attachmentCurrent).toBe(
        false,
      );
      expect(
        onboardingProgress(onboardingFacts(settings, fixtureBuildId))[4],
      ).toBe(false);
    },
  );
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

describe("ordinary ChatGPT Computer setup", () => {
    it("keeps external attachment unverified without the current receipt", () => {
    const settings = guidedSettingsFixture();
    settings.connectors.secureMcp.attachment = null;
    settings.setup.connect.verified = null;
    expect(
      onboardingProgress(onboardingFacts(settings, fixtureBuildId), "external"),
    ).toEqual([true, true, true, false, false]);
    settings.setup.connect.outcomeUnknown = true;
    expect(
      onboardingProgress(
        onboardingFacts(settings, fixtureBuildId),
        "external",
      )[2],
    ).toBe(false);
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
