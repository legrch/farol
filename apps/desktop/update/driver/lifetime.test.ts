import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { InstalledUpdater } from "../../../../src/modules/release/app/installed";
import type { InstalledUpdaterPorts } from "../../../../src/modules/release/contract/updater";
import { decidedPorts } from "../../../../tests/support/decided-ports";
import { pipe } from "../../../../tests/support/update-pipe";
import { UpdateDriver } from "./driver.ts";

describe("the update driver before its first state", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("reads before the first state what a new updater gives", () => {
    const wire = pipe();
    const today = new InstalledUpdater(
      decidedPorts(wire.ports as unknown as InstalledUpdaterPorts),
    );
    expect(wire.driver.snapshot()).toStrictEqual(today.snapshot());
    expect(wire.driver.ownerHandoffSafe()).toBe(today.ownerHandoffSafe());
    expect(wire.driver.automaticUpdatePreference()).toStrictEqual(
      today.automaticUpdatePreference(),
    );
    expect(wire.driver.installOnQuitPreference()).toStrictEqual(
      today.installOnQuitPreference(),
    );
    expect(wire.driver.normalQuitUpdateState()).toStrictEqual(
      today.normalQuitUpdateState(),
    );
    const bare = {
      publish() {},
      cancelPending() {},
    } as unknown as InstalledUpdaterPorts;
    expect(new UpdateDriver(wire.client, bare).snapshot()).toStrictEqual(
      new InstalledUpdater(decidedPorts(bare)).snapshot(),
    );
  });
});
