import { expect, it } from "vitest";
import type { ProductSettings } from "./contract";
import { connectorRuntimeUncertain, credentialFenced } from "./uncertainty";

const settings = (
  state: string | undefined,
  outcomeUnknown: boolean,
  appVerificationPending?: boolean,
) =>
  ({
    connectors: {
      secureMcp: {
        runtime: state ? { state } : undefined,
        appVerificationPending,
      },
    },
    setup: { connect: { outcomeUnknown } },
  }) as unknown as ProductSettings;

it.each([
  ["outcome_unknown", false, true, true],
  [undefined, true, undefined, true],
  ["ready", true, false, true],
  ["ready", true, true, false],
  ["ready", false, undefined, false],
] as const)(
  "runtime %s, unknown connect %s, app check pending %s is uncertain=%s",
  (state, unknown, pending, expected) => {
    expect(connectorRuntimeUncertain(settings(state, unknown, pending))).toBe(
      expected,
    );
  },
);

it("knows the fence of a key change from anything else that is unknown", () => {
  const document = (held: object, outcomeUnknown = true) =>
    ({
      connectors: {
        secureMcp: {
          runtime: null,
          challenge: null,
          attachment: null,
          ...held,
        },
      },
      setup: { connect: { outcomeUnknown } },
    }) as unknown as ProductSettings;
  expect(credentialFenced(document({}))).toBe(true);
  expect(credentialFenced(document({ appVerificationPending: false }))).toBe(
    true,
  );
  expect(credentialFenced(document({}, false))).toBe(false);
  for (const held of [
    { appVerificationPending: true },
    { runtime: { state: "ready" } },
    { runtime: { state: "outcome_unknown" } },
    { challenge: {} },
    { attachment: {} },
  ])
    expect(credentialFenced(document(held)), JSON.stringify(held)).toBe(false);
});
