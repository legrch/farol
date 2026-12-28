import { describe, expect, it } from "vitest";
import type { OnboardingFacts } from "../../../ipc/computer/onboarding";
import { externalConnectorChallengeAllowed } from "./challenge";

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
