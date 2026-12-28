import { expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { readySettings } from "../../../../../tests/renderer/setup-fixture";
import { checkedTime, previousAppCheck } from "./checked";

const of = (settings: ReturnType<typeof readySettings>) =>
  ({
    configuration: { status: "ready", settings },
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

it("tells a verification of these settings from an earlier one", () => {
  const settings = readySettings(true);
  const connector = settings.connectors.secureMcp;
  connector.lastVerifiedAttachment = connector.attachment;
  const when = new Date(connector.attachment!.verifiedAt).toLocaleString();
  expect(previousAppCheck(of(settings))).toEqual({
    when,
    currentSettings: true,
  });
  connector.generation += 1;
  expect(previousAppCheck(of(settings))).toEqual({
    when,
    currentSettings: false,
  });
  connector.lastVerifiedAttachment = null;
  expect(previousAppCheck(of(settings))).toBeNull();
  expect(previousAppCheck(unread)).toBeNull();
});
