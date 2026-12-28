import { expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { connectionUnderWay } from "./facts";

it.each([
  ["connection.start", true, true],
  ["connector.repair", true, true],
  ["connection.health", false, false],
  ["connector.verify-app", true, false],
])("counts %s under way (%s) as %s", (kind, inFlight, under) => {
  const entry = {
    kind,
    outcome: "pending",
    inFlight,
  } as unknown as WindowSnapshot["activity"][number];
  expect(connectionUnderWay([entry])).toBe(under);
});
