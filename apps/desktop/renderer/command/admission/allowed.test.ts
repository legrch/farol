import { published } from "../../../../../tests/fixtures/steps";
import { expect, it } from "vitest";
import {
  fixtureBuildId,
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../../../../../tests/fixtures/guided-onboarding";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { initial } from "../../window/snapshot";
import { commandAllowed } from "./allowed";

const current: WindowSnapshot = {
  ...initial,
  status: "current",
  runtime: "ready",
  buildId: fixtureBuildId,
  configuration: published(guidedSettingsFixture(), fixtureBuildId),
};
const after = (kind: string, state: Intent["state"], subject = "") => {
  const id = `settings:${kind}:${subject}`;
  return { ...current, intents: { [id]: { id, state, code: null } } };
};

it("admits a command of a current window alone", () => {
  expect(commandAllowed(current, "computer.rename")).toBe(true);
  for (const change of [
    { status: "stale" },
    { runtime: "starting" },
    { buildId: null },
    { configuration: null },
  ] as const)
    expect(commandAllowed({ ...current, ...change }, "computer.rename")).toBe(
      false,
    );
});

it("sends the Stop over an unknown one, and never beside a pending one", () => {
  const stop = (state: Intent["state"]) =>
    commandAllowed(after("connector.stop", state), "connector.stop");
  expect(stop("unknown")).toBe(true);
  expect(stop("pending")).toBe(false);
});

it("lets nothing unknown hold what takes access away", () => {
  const lost = after("connector.start", "unknown");
  const reduces = (reduced: boolean) =>
    commandAllowed(
      lost,
      "computer.guide-folder",
      fixtureWorkspaceId,
      [],
      reduced,
    );
  expect(reduces(true)).toBe(true);
  expect(reduces(false)).toBe(false);
  expect(commandAllowed(lost, "computer.keep-settings")).toBe(true);
});

it("knows the folder a command names", () => {
  expect(
    commandAllowed(current, "computer.guide-folder", fixtureWorkspaceId),
  ).toBe(true);
  expect(commandAllowed(current, "computer.guide-folder", "another")).toBe(
    false,
  );
});
