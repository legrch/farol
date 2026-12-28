import { expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { connectorVerificationInFlight } from "./verifying";

const empty = { activity: [], intents: {} } as unknown as WindowSnapshot;

it("counts a test under way of this window or of the log, and no other", () => {
  const running = (id: string, started = true) =>
    connectorVerificationInFlight(empty, [
      {
        id,
        state: "pending",
        code: null,
        ...(started ? { inFlight: true as const } : {}),
      },
    ]);
  expect(running("settings:connector.verify-app:")).toBe(true);
  expect(running(`settings:connector.verify-app:${"a".repeat(64)}`)).toBe(true);
  expect(running("settings:connector.verify-separate-app:")).toBe(true);
  expect(running("settings:connector.verify-app:", false)).toBe(false);
  expect(running("settings:connector.check-attachment:")).toBe(false);
  const logged = {
    ...empty,
    activity: [
      { kind: "connector.verify-app", outcome: "pending", inFlight: true },
    ],
  } as unknown as WindowSnapshot;
  expect(connectorVerificationInFlight(logged)).toBe(true);
  expect(connectorVerificationInFlight(empty)).toBe(false);
});
