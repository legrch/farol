import { published } from "../fixtures/steps";
// The replies and windows that the tests of what each entity adopts share.
import { initial } from "../../apps/desktop/renderer/window/snapshot";
import type { Answer, Answered } from "../../apps/desktop/renderer/kit/steps";
import { classifyConfigurationResponse } from "../../apps/desktop/renderer/command/outcome";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";
import { settings } from "./fixture";

export const buildId: string = "3".repeat(64);
export const otherBuild: string = "4".repeat(64);
export const op: string = "44444444-4444-4444-8444-444444444444";
export const otherOp: string = "88888888-8888-4888-8888-888888888888";
export const confirmation: string = "77777777-7777-4777-8777-777777777777";
export const session: string = "55555555-5555-4555-8555-555555555555";
export const workspaceId: string = "22222222-2222-4222-8222-222222222222";

export function ready(revision = 1): WindowSnapshot["configuration"] {
  return published(settings(revision));
}
export function snapshot(
  overrides: Partial<WindowSnapshot> = {},
): WindowSnapshot {
  return {
    ...initial,
    status: "current",
    buildId,
    configuration: ready(),
    ...overrides,
  };
}

// A reply is built the way the bridge sends it and parsed by the real
// classifier, so every fixture here is a value the window can receive.
export function answeredResult(
  body: Readonly<Record<string, unknown>>,
  ok = true,
): Answered {
  const outcome = classifyConfigurationResponse({
    settled: "fulfilled",
    value: {
      ok,
      ...(ok ? {} : { error: "SETTINGS_INPUT_INVALID" }),
      snapshot: ready(2),
      ...body,
    },
  });
  if (outcome.kind === "unconfirmed") throw new Error("fixture unconfirmed");
  return outcome;
}

/** The answer a step finds: the newest one, in a window that did not move. */
export function answer(
  outcome: Answered,
  overrides: Partial<Answer> = {},
): Answer {
  return {
    before: snapshot(),
    now: snapshot(),
    outcome,
    evidence: outcome.result.ok ? outcome.result.evidence : undefined,
    revision: 1,
    latest: true,
    ...overrides,
  };
}
