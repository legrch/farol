import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  atRest,
  choices,
  commandPending,
  holding,
  named,
  notOpen,
  offered,
  ok,
  pipe,
  quit,
  settle,
} from "../../../../tests/support/update-pipe";

const quitUnknown = {
  status: "unknown",
  code: "UPDATE_QUIT_OUTCOME_UNKNOWN",
};

describe("a normal Quit through the update driver", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it.each(["silent", "pending"])(
    "gives a Quit that is %s at its deadline as unknown",
    async (how) => {
      const wire = pipe();
      await wire.ready(choices);
      let receipt: unknown;
      void wire.driver.applyOnNormalQuit(quit).then((value) => {
        receipt = value;
      });
      if (how === "pending") {
        for (let ask = 0; ask < 3; ask++) {
          (await wire.take("quit")).reply(commandPending);
          await vi.advanceTimersByTimeAsync(100);
        }
      }
      await vi.advanceTimersByTimeAsync(1_999 - (how === "pending" ? 300 : 0));
      expect(receipt).toBeUndefined();
      await vi.advanceTimersByTimeAsync(1);
      expect(receipt).toStrictEqual(quitUnknown);
      expect(wire.driver.normalQuitUpdateState()).toStrictEqual({
        status: "settled",
        deadlineAt: 3_000,
        receipt: quitUnknown,
      });
    },
  );

  it("never calls a Quit whose channel was lost skipped", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const receipt = wire.driver.applyOnNormalQuit(quit);
    await wire.take("quit");
    await wire.lose();
    await expect(receipt).resolves.toStrictEqual(quitUnknown);
  });

  // Go starts nothing more, and may not apply; nobody waits for its reply.
  it.each([
    ["before the first state", false, 3_000, "UPDATE_QUIT_OWNER_UNAVAILABLE"],
    ["past its deadline", true, 1_000, "UPDATE_QUIT_DEADLINE_EXPIRED"],
  ])("tells Go of a Quit that comes %s", async (_when, open, at, code) => {
    const wire = pipe();
    if (open) await wire.ready(choices);
    else void wire.driver.initialize();
    expect(
      await wire.driver.applyOnNormalQuit({
        kind: "ordinary-quit",
        deadlineAt: at,
      }),
    ).toStrictEqual({ status: "skipped", code });
    expect(wire.sent("quit").map(({ body }) => body)).toMatchObject([
      {
        kind: "ordinary-quit",
        deadlineAt: String(at),
        eligibility: "unconfirmed",
      },
    ]);
  });

  // A first ask that Go refused ran nothing; one it held may have.
  it("calls a refused Quit skipped only where Go never held it", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const receipt = wire.driver.applyOnNormalQuit(quit);
    expect(wire.driver.applyOnNormalQuit(quit)).toBe(receipt);
    (await wire.take("quit")).reply(notOpen);
    await expect(receipt).resolves.toStrictEqual({
      status: "skipped",
      code: "UPDATE_QUIT_OWNER_UNAVAILABLE",
    });
    expect(wire.sent("quit")).toHaveLength(1);

    const held = pipe();
    await held.ready(choices);
    const later = held.driver.applyOnNormalQuit(quit);
    (await held.take("quit")).reply(commandPending);
    await settle();
    await vi.advanceTimersByTimeAsync(49);
    expect(held.sent("quit")).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    (await held.take("quit")).reply(notOpen);
    await expect(later).resolves.toStrictEqual(quitUnknown);
  });

  it("shows what Go shows after a Quit before it gives the receipt", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const receipt = wire.driver.applyOnNormalQuit(quit).then((value) => ({
      value,
      view: wire.driver.snapshot(),
    }));
    wire.state = atRest({ ...choices, view: offered });
    (await wire.take("quit")).reply(
      ok({ status: "skipped", code: "UPDATE_QUIT_NOT_READY" }),
    );
    expect(await receipt).toMatchObject({
      value: { status: "skipped", code: "UPDATE_QUIT_NOT_READY" },
      view: offered,
    });
  });

  it("gives a Quit after a loss the outcome the loss left unknown", async () => {
    const wire = await holding();
    await wire.effect({ effect: "3", kind: "restart", package: named });
    await wire.lose();
    const asked = wire.log.length;
    expect(await wire.driver.applyOnNormalQuit(quit)).toStrictEqual({
      status: "unknown",
      code: "UPDATE_HANDOFF_UNKNOWN",
    });
    const rested = pipe();
    await rested.ready(choices);
    await rested.lose();
    expect(await rested.driver.applyOnNormalQuit(quit)).toStrictEqual({
      status: "skipped",
      code: "UPDATE_QUIT_OWNER_UNAVAILABLE",
    });
    expect(wire.log).toHaveLength(asked);
  });
});
