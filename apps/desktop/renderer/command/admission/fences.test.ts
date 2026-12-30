import { published } from "../../../../../tests/fixtures/steps";
import { expect, it, vi } from "vitest";
import {
  fixtureBuildId,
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
  configuration: published(guidedSettingsFixture(), fixtureBuildId),
};
const over = (...intents: Intent[]): WindowSnapshot => ({
  ...current,
  intents: Object.fromEntries(intents.map((intent) => [intent.id, intent])),
});
const lost = (id: string): Intent => ({ id, state: "unknown", code: null });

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
