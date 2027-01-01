import { expect, it } from "vitest";
import type { ProductSettings } from "./contract";
import { connectorRuntimeUncertain } from "./uncertainty";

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
