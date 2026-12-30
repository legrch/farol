import { published } from "../../../../../tests/fixtures/steps";
import { expect, it } from "vitest";
import type { WindowSnapshot } from "../../contract/snapshot";
import { readySettings } from "../../../../../tests/renderer/setup-fixture";
import { checkedTime } from "./checked";

const of = (settings: ReturnType<typeof readySettings>) =>
  ({
    configuration: published(settings),
  }) as unknown as WindowSnapshot;
const unread = { configuration: null } as unknown as WindowSnapshot;

it("says when the connection was checked, or that the time is unknown", () => {
  const settings = readySettings(true);
  const runtime = settings.connectors.secureMcp.runtime!;
  expect(checkedTime(of(settings))).toBe(
    new Date(runtime.observedAt).toLocaleTimeString(undefined, {
      hour: "2-digit",
      minute: "2-digit",
    }),
  );
  settings.connectors.secureMcp.runtime = null;
  expect(checkedTime(of(settings))).toBe("time unavailable");
  expect(checkedTime(unread)).toBe("time unavailable");
});
