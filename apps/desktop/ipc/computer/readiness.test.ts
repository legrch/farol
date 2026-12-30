import { expect, it } from "vitest";
import { guidedSettingsFixture } from "../../../../tests/fixtures/guided-onboarding";
import { savedSignIn } from "./readiness";

const verifiedRecord = {
  profile: "computer.local.read/1",
  configRevision: 1,
  workspaceId: null,
  runtimeGeneration: "runtime",
  buildId: "a".repeat(64),
  protocol: "readonly-workspace/1",
  verifiedAt: "2026-01-01T00:00:00.000Z",
};

it.each([
  ["blank", {}, false],
  ["reachable", { reachable: "reachable" }, false],
  ["configured", { configured: true }, false],
  ["needs action", { needsAction: "Sign in" }, false],
  ["verified", { verified: verifiedRecord }, true],
  [
    "saved check with an unreachable page",
    { verified: verifiedRecord, reachable: "unreachable" },
    true,
  ],
  [
    "stale",
    { verified: { ...verifiedRecord, buildId: "b".repeat(64) } },
    false,
  ],
  ["unavailable", { unavailable: "Page unavailable" }, false],
  ["unreachable", { reachable: "unreachable" }, false],
  ["unknown", { verified: verifiedRecord, outcomeUnknown: true }, false],
] as const)("reads the saved sign-in check for %s", (_, fields, expected) => {
  const settings = guidedSettingsFixture();
  Object.assign(
    settings.setup.chatgpt,
    { verified: null, outcomeUnknown: false },
    fields,
  );
  expect(savedSignIn(settings, verifiedRecord.buildId)).toBe(expected);
});
