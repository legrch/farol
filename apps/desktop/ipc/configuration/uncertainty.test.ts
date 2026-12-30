import { expect, it } from "vitest";
import type { ProductSettings } from "./contract";
import { connectorRuntimeUncertain, credentialFenced } from "./uncertainty";

const document = (runtime: object | null, outcomeUnknown: boolean) =>
  ({
    connectors: { secureMcp: { runtime } },
    setup: { connect: { outcomeUnknown } },
  }) as unknown as ProductSettings;

it.each([
  ["outcome_unknown", false, true],
  [null, true, true],
  ["ready", true, true],
  ["ready", false, false],
  [null, false, false],
] as const)(
  "runtime %s, unknown connect %s is uncertain=%s",
  (state, unknown, expected) => {
    expect(
      connectorRuntimeUncertain(document(state && { state }, unknown)),
    ).toBe(expected);
  },
);

it("knows the fence of a key change from anything else that is unknown", () => {
  expect(credentialFenced(document(null, true))).toBe(true);
  expect(credentialFenced(document(null, false))).toBe(false);
  for (const state of ["ready", "outcome_unknown"])
    expect(credentialFenced(document({ state }, true)), state).toBe(false);
});
