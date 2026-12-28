import type { OnboardingFacts } from "../../../ipc/computer/onboarding";

export function externalConnectorChallengeAllowed(
  facts: OnboardingFacts,
): boolean {
  return (
    facts.available &&
    (!facts.hasFolder || facts.folder === "ready") &&
    facts.runtimeCurrent &&
    facts.verificationIdentity !== null &&
    !facts.attachmentCurrent &&
    !facts.outcomeUnknown
  );
}
