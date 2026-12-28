import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  choices,
  commandPending,
  given,
  named,
  notOpen,
  ok,
  outcome,
  pipe,
  ready,
  replaced,
  settle,
} from "../../../../tests/support/update-pipe";

const closeUnconfirmed = outcome({
  status: "unknown",
  code: "update_close_unconfirmed",
});

describe("the close of the update driver", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("joins a close by asking again, once for every caller", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const closing = wire.driver.close();
    expect(wire.driver.close()).toBe(closing);
    (await wire.take("close")).reply(commandPending);
    await vi.advanceTimersByTimeAsync(100);
    (await wire.take("close")).reply(ok());
    await closing;
    expect(wire.sent("close")).toHaveLength(2);
  });

  it("rejects a close Go did not confirm", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const closing = wire.driver.close();
    const rejected = expect(closing).rejects.toThrow(
      "UPDATE_NOTICE_OUTCOME_UNKNOWN",
    );
    (await wire.take("close")).reply(closeUnconfirmed);
    await rejected;
  });

  // Each of these is what Quit can find under way. The close must not end
  // before the port did, or the core goes before the answer reaches Go and the
  // process before a choice is written.
  it.each([
    ["a check", { kind: "discover" }, "discover"],
    ["a download", { kind: "download" }, "download"],
    [
      "a consent write",
      { kind: "writeAutomaticUpdatePreference", enabled: true },
      "writeAutomaticUpdatePreference",
    ],
    [
      "an apply",
      { kind: "applyOnQuit", package: named, deadlineAt: "5000" },
      "applyOnQuit",
    ],
  ] as const)(
    "waits on close for %s under way and answers it",
    async (_stage, effect, port) => {
      const wire = pipe();
      let finish!: (value: unknown) => void;
      wire.ports.recover!.mockImplementationOnce(async () => ({
        ok: true,
        update: ready,
      }));
      await wire.ready(choices);
      await wire.effect({ effect: "1", kind: "recover" });
      await wire.answered("1");
      wire.ports[port]!.mockImplementation(
        () =>
          new Promise((resolve) => {
            finish = resolve;
          }),
      );
      await wire.effect({ effect: "3", ...effect });
      let closed = false;
      const closing = wire.driver.close().then(() => {
        closed = true;
      });
      (await wire.take("close")).reply(ok());
      await settle();
      expect(closed).toBe(false);
      expect(wire.sent("answer")).toHaveLength(1);
      finish(given[port]);
      await wire.answered("3");
      await closing;
      expect(wire.ports[port]).toHaveBeenCalledOnce();
    },
  );

  it("cancels at its close where no core came after", async () => {
    const wire = pipe();
    await wire.ready(choices);
    await wire.lose();
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
    await wire.driver.close();
    expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    expect(replaced(wire)).toBeNull();
  });

  it("gives a close five refusals, 50 ms apart, and confirms none", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const rejected = expect(wire.driver.close()).rejects.toThrow(
      "UPDATE_NOTICE_OUTCOME_UNKNOWN",
    );
    for (let refusal = 1; refusal < 5; refusal++) {
      (await wire.take("close")).reply(notOpen);
      await settle();
      await vi.advanceTimersByTimeAsync(49);
      expect(wire.sent("close")).toHaveLength(refusal);
      await vi.advanceTimersByTimeAsync(1);
    }
    (await wire.take("close")).reply(notOpen);
    await rejected;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(wire.sent("close")).toHaveLength(5);
  });
});
