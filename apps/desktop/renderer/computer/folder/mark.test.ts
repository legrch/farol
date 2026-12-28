import { expect, it } from "vitest";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../../../../../tests/fixtures/guided-onboarding";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { initial } from "../../window/snapshot";
import { folderCheck, onlyFileMark } from "./mark";

function marked(...intents: Intent[]): WindowSnapshot {
  const settings = guidedSettingsFixture();
  settings.setup.computer.outcomeUnknown = true;
  return {
    ...initial,
    status: "current",
    runtime: "ready",
    buildId: fixtureBuildId,
    configuration: { status: "ready", settings, folderCheck: "waiting" },
    intents: Object.fromEntries(intents.map((intent) => [intent.id, intent])),
  };
}
const lost: Intent = {
  id: "settings:connector.start:",
  state: "unknown",
  code: null,
};

it("knows the mark from any other unknown outcome", () => {
  expect(onlyFileMark(marked())).toBe(true);
  expect(onlyFileMark(marked(lost))).toBe(false);
  expect(onlyFileMark(marked(), [lost])).toBe(false);
  expect(
    onlyFileMark({
      ...marked(),
      configuration: { status: "ready", settings: guidedSettingsFixture() },
    }),
  ).toBe(false);
});

it("says a check that waits as one that runs", () => {
  expect(folderCheck(marked())).toBe("checking");
  expect(folderCheck(initial)).toBeUndefined();
});
