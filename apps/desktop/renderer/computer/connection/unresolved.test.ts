import { published } from "../../../../../tests/fixtures/steps";
import { expect, it } from "vitest";
import { settings } from "../../../../../tests/renderer/fixture";
import type { WindowSnapshot } from "../../contract/snapshot";
import { initial } from "../../window/snapshot";
import { earlierClientRowCause, runtimeRows, stopRowCause } from "./unresolved";

const row = (at: number, kind: string) =>
  ({
    id: `${kind}:${at}`,
    at,
    kind,
    code: "CONNECTOR_EARLIER_CLIENT_ENDING",
  }) as WindowSnapshot["activity"][number];
function told(
  change: Partial<WindowSnapshot> = {},
  state?: "outcome_unknown",
): WindowSnapshot {
  const value = settings();
  value.connectors.secureMcp.runtime = (
    state ? { state } : null
  ) as typeof value.connectors.secureMcp.runtime;
  return {
    ...initial,
    configuration: {
      ...published(value),
      earlierClient: "closing",
    },
    ...change,
  };
}
const older = row(1, "connection.stop");
const newer = row(2, "connection.start");

it("speaks for the newest stop, start or repair alone", () => {
  const both = told({ activity: [newer, older] });
  expect(stopRowCause(both, older)).toBe(
    "This earlier Stop was not confirmed. Check the current connection status.",
  );
  expect(earlierClientRowCause(both, older)).toBeNull();
  expect(earlierClientRowCause(both, newer)).toBe(
    "The previous connection is still closing. You may start again when it has closed.",
  );
  expect(
    earlierClientRowCause({ ...both, engine: "stopped" }, newer),
  ).toBeNull();
});

it("points at Disconnect only while something may run", () => {
  expect(stopRowCause(told({}, "outcome_unknown"), older)).toContain(
    "press Disconnect again",
  );
  expect(stopRowCause(told(), older)).toBe(
    "This Stop was not confirmed. Check the current connection status.",
  );
  expect(stopRowCause(told(), older, true)).toBe(
    "This Stop was not confirmed.",
  );
});

it("lists a connection whose saved state is unknown", () => {
  expect(runtimeRows(told())).toEqual([]);
  expect(runtimeRows(told({}, "outcome_unknown"))).toMatchObject([
    { id: "connection-runtime", state: "unknown" },
  ]);
  expect(
    runtimeRows(told({ engine: "stopped" }, "outcome_unknown"))[0]?.cause,
  ).toBe("The connection operation has no confirmed result.");
});
