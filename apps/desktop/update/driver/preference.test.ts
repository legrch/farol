import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  choices,
  closedThere,
  notOpen,
  ok,
  outcome,
  pipe,
} from "../../../../tests/support/update-pipe";

describe("the owner's choices through the update driver", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  // Refused, nothing was written; any other end leaves the choice unknown.
  it.each([
    [notOpen, "refused", "UNAVAILABLE"],
    [closedThere, "refused", "UNAVAILABLE"],
    [
      outcome({ status: "unavailable", code: "update_busy" }),
      "unknown",
      "OUTCOME_UNKNOWN",
    ],
    [
      outcome({ status: "unknown", code: "update_outcome_unknown" }),
      "unknown",
      "OUTCOME_UNKNOWN",
    ],
    [ok({ status: "other" }), "unknown", "OUTCOME_UNKNOWN"],
  ])("says what became of a choice from Go's reply, %#", async (...row) => {
    const [reply, status, code] = row;
    const wire = pipe();
    await wire.ready(choices);
    const automatic = wire.driver.setAutomaticUpdatePreference(true);
    (await wire.take("automatic")).reply(reply);
    expect(await automatic).toStrictEqual({
      status,
      code: `UPDATE_AUTOMATIC_PREFERENCE_${code}`,
    });
    const onQuit = wire.driver.setInstallOnQuitPreference(true);
    (await wire.take("onquit")).reply(reply);
    expect(await onQuit).toStrictEqual({
      status,
      code: `UPDATE_QUIT_PREFERENCE_${code}`,
    });
  });
});
