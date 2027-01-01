import { expect, it } from "vitest";
import { published } from "../../../../tests/fixtures/steps";
import { guidedSettingsFixture } from "../../../../tests/fixtures/guided-onboarding";
import { connectionIdentity } from "./onboarding";

it("distinguishes a new app choice while the folder picker is open", () => {
  const before = published(guidedSettingsFixture());
  if (!before.assessment) throw new Error("Missing assessment");
  const after = {
    ...before,
    assessment: { ...before.assessment, selectedApp: "Another" },
  };
  expect(connectionIdentity(before)).not.toBe(connectionIdentity(after));
});
