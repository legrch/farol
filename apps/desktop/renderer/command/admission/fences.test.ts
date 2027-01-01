import { published } from "../../../../../tests/fixtures/steps";
import { expect, it, vi } from "vitest";
import {
  fixtureBuildId,
  fixtureWorkspaceId,
  guidedSettingsFixture,
} from "../../../../../tests/fixtures/guided-onboarding";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { initial } from "../../window/snapshot";
import { dependencyFences, fencingIntents } from "./fences";

const current: WindowSnapshot = {
  ...initial,
  status: "current",
  runtime: "ready",
  buildId: fixtureBuildId,
  configuration: {
    ...published(guidedSettingsFixture(), fixtureBuildId),
    assessment: {
      buildId: fixtureBuildId,
      runtimeCurrent: false,
      confirmed: false,
      connectorUncertain: false,
      taskReady: false,
      folders: [
        {
          workspaceId: fixtureWorkspaceId,
          checked: false,
          readCandidate: false,
        },
      ],
      holds: {
        ordinary: false,
        recovering: false,
        checking: false,
        chat: false,
      },
    },
  },
};
const over = (...intents: Intent[]): WindowSnapshot => ({
  ...current,
  intents: Object.fromEntries(intents.map((intent) => [intent.id, intent])),
});
const lost = (id: string): Intent => ({ id, state: "unknown", code: null });

it("uses the hold for the click and adds the chat hold only on conflict", () => {
  const ready = current.configuration;
  if (ready?.status !== "ready" || !ready.assessment)
    throw new Error("Missing assessment");
  const assessment = {
    ...ready.assessment,
    holds: { ordinary: true, recovering: false, checking: true, chat: true },
  };
  const shown = { ...current, configuration: { ...ready, assessment } };
  expect(dependencyFences(shown, "computer").unknown).toBe(true);
  expect(dependencyFences(shown, "computer", [], true).unknown).toBe(false);
  expect(dependencyFences(shown, "chat", [], true).unknown).toBe(true);
  expect(dependencyFences(shown, "shared", [], true).unknown).toBe(true);
  expect(dependencyFences(shown, "model", [], true).unknown).toBe(false);
  expect(dependencyFences(shown, "computer", [], false, true).unknown).toBe(
    true,
  );
  assessment.holds.checking = false;
  expect(dependencyFences(shown, "computer", [], false, true).unknown).toBe(
    false,
  );
  const pending = {
    ...lost("settings:computer.rename:"),
    state: "pending" as const,
  };
  expect(dependencyFences(shown, "computer", [pending], true)).toEqual({
    pending: true,
    unknown: false,
  });
  expect(dependencyFences(shown, "computer", [lost(pending.id)], true)).toEqual(
    { pending: false, unknown: true },
  );
});

it("holds an unassessed reply even when its records look settled", () => {
  const shown = {
    ...current,
    configuration: {
      status: "ready" as const,
      settings: guidedSettingsFixture(),
    },
  };
  expect(dependencyFences(shown, "computer").unknown).toBe(true);
});

it("tells what is under way from what nobody knows", () => {
  const rename = "settings:computer.rename:";
  expect(dependencyFences(current, "computer")).toEqual({
    pending: false,
    unknown: false,
  });
  expect(
    dependencyFences(over({ ...lost(rename), state: "pending" }), "chat"),
  ).toEqual({ pending: true, unknown: false });
  expect(dependencyFences(over(lost(rename)), "chat")).toEqual({
    pending: false,
    unknown: true,
  });
});

it("holds only what leans on the same thing, and names what holds", () => {
  const held = over(lost("settings:model.rollback:"));
  const holds = vi.fn();
  const fences = (target: "computer" | "model") =>
    dependencyFences(held, target, [], false, false, holds).unknown;
  expect(fences("computer")).toBe(false);
  expect(holds).not.toHaveBeenCalled();
  expect(fences("model")).toBe(true);
  expect(holds).toHaveBeenCalledWith(held.intents["settings:model.rollback:"]);
});

it("counts neither an export, a read value nor a test's own attempt", () => {
  const settled = over(
    lost("settings:support.export:"),
    { ...lost("settings:computer.rename:"), savedValueRead: true },
    lost("connection-test:run:11111111-1111-4111-8111-111111111111"),
  );
  expect(dependencyFences(settled, "computer").unknown).toBe(false);
  expect(fencingIntents(settled).map((intent) => intent.id)).toEqual([
    "connection-test:run:11111111-1111-4111-8111-111111111111",
  ]);
});
