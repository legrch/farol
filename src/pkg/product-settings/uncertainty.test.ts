import { expect, it } from "vitest";
import type { ProductSettings } from "./contract";
import { connectorRuntimeUncertain } from "./uncertainty";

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
