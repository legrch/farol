import { describe, expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import {
  connectorVerificationInFlight,
  isConnectorVerifyKey,
} from "./verifying";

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

describe("the key of a check of the app", () => {
  const sha = "a".repeat(64);
  it.each([
    ["settings:connector.verify-app:", true],
    [`settings:connector.verify-app:${sha}`, true],
    [`settings:connector.verify-separate-app:${sha}`, true],
    ["settings:connector.verify-app:abc", false],
    [`settings:connector.verify-app:${sha}0`, false],
    [`settings:connector.verify-app:${sha.toUpperCase()}`, false],
    ["settings:connector.start:", false],
    ["settings:chatgpt.verify:", false],
    [`x:settings:connector.verify-app:${sha}`, false],
  ])("isConnectorVerifyKey(%s) is %s", (key, expected) =>
    expect(isConnectorVerifyKey(key)).toBe(expected),
  );
});
