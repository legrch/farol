import { expect, it } from "vitest";
import type { Intent } from "../../../../../src/ui/renderer/contract";
import { keepsOwnAttempt, refusalAnswered } from "./attempt";

const first = "11111111-1111-4111-8111-111111111111";
const second = "22222222-2222-4222-8222-222222222222";
const of = (id: string, state: Intent["state"], more = {}): Intent => ({
  id,
  state,
  code: null,
  ...more,
});
const answered = (refusal: Intent, ...later: Intent[]) =>
  refusalAnswered(
    refusal,
    Object.fromEntries([refusal, ...later].map((item) => [item.id, item])),
  );

it("answers a refused test by a later one of the same kind that passed", () => {
  const refusal = of(`deep-test:run:${first}`, "refused");
  const next = `deep-test:run:${second}`;
  expect(answered(refusal, of(next, "applied"))).toBe(true);
  expect(answered(refusal, of(next, "refused"))).toBe(false);
  expect(answered(refusal, of(next, "applied", { cancelled: true }))).toBe(
    false,
  );
  expect(
    answered(refusal, of(`connection-test:run:${second}`, "applied")),
  ).toBe(false);
  expect(
    answered(
      of("settings:connector.start:", "refused"),
      of("settings:connector.start:again", "applied"),
    ),
  ).toBe(false);
});

it("leaves the custody of a test with its own attempt", () => {
  expect(keepsOwnAttempt(`deep-test:status:${first}`)).toBe(true);
  expect(keepsOwnAttempt(`connection-test:run:${first}`)).toBe(true);
  expect(keepsOwnAttempt("deep-test:run:")).toBe(false);
  expect(keepsOwnAttempt(`observe:${first}`)).toBe(false);
});
