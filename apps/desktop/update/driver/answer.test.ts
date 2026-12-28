import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { choices, pipe } from "../../../../tests/support/update-pipe";

describe("a port's result as the update driver answers it", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it.each([
    [true, "required"],
    [false, "not-required"],
    [undefined, "unstated"],
  ])("says a known failure's recovery %s as %s", async (said, recovery) => {
    const wire = pipe({
      discover: vi.fn(async () => ({
        ok: false,
        code: "UPDATE_NETWORK_FAILURE",
        ...(said === undefined ? {} : { recoveryRequired: said }),
      })),
    });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "discover" });
    expect(await wire.answered("1")).toStrictEqual({
      result: "refused",
      code: "UPDATE_NETWORK_FAILURE",
      recovery,
    });
  });
});
