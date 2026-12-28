import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  atRest,
  choices,
  closedThere,
  commandPending,
  hex,
  holding,
  lostChannel,
  named,
  notOpen,
  offered,
  ok,
  pipe,
  restart,
  settle,
} from "../../../../tests/support/update-pipe";

describe("the state of the engine as the update driver follows it", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("performs nothing handed out in the turn the channel was lost", async () => {
    const wire = await holding();
    const next = await wire.take("next");
    void wire.driver.check(true);
    const check = await wire.take("check");
    check.reply(lostChannel);
    next.reply(
      ok({ effect: { effect: "3", kind: "restart", package: named } }),
    );
    await settle();
    expect(wire.ports.restart).not.toHaveBeenCalled();
    // Nothing is unknown: the ready package is simply out of reach.
    expect(wire.driver.snapshot()).toMatchObject({
      phase: "unavailable",
      code: "UPDATE_RESTART_REQUIRED",
    });
    expect(wire.sent("answer")).toHaveLength(2);
  });

  it("asks for a restart when a publication's answer is lost", async () => {
    const wire = pipe();
    await wire.ready(choices);
    wire.state = atRest({ ...choices, view: offered });
    await wire.effect({ effect: "1", kind: "publish", view: offered });
    const answer = await wire.take("answer");
    answer.fail(new Error("pipe closed"));
    await settle();
    expect(wire.driver.snapshot()).toMatchObject({
      phase: "unavailable",
      code: "UPDATE_RESTART_REQUIRED",
    });
    expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    expect(wire.sent("answer")).toHaveLength(1);
  });

  it("performs an effect Go hands out twice only once", async () => {
    const skip = vi.fn(async () => ({ ok: true }));
    const wire = pipe({ skip });
    await wire.ready(choices);
    const effect = { effect: "1", kind: "skip", buildId: hex("a") };
    await wire.effect(effect);
    await wire.effect(effect);
    await wire.answered("1");
    await wire.effect(effect);
    expect(skip).toHaveBeenCalledTimes(1);
    expect(wire.sent("answer")).toHaveLength(1);
  });

  it("does not hold a cancel or a publication behind a download", async () => {
    let finish!: (value: unknown) => void;
    const download = vi.fn(
      () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    );
    const wire = pipe({ download });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "download" });
    await wire.effect({ kind: "cancelPending" });
    await wire.effect({ effect: "2", kind: "publish", view: offered });
    expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    expect(wire.ports.publish).toHaveBeenCalledTimes(1);
    await wire.answered("2");
    finish({ ok: false, code: "UPDATE_DOWNLOAD_CANCELLED" });
    expect(await wire.answered("1")).toMatchObject({ result: "refused" });
  });

  // The order in which an effect passes: the state it moved, the port, the
  // question what Go shows since, its answer, and that question again.
  it("performs an effect before it asks what Go shows, and answers after", async () => {
    const passed: string[] = [];
    const wire = pipe({
      publish: vi.fn(() => {
        passed.push(`publish, safe ${wire.driver.ownerHandoffSafe()}`);
      }),
      skip: vi.fn(async () => {
        passed.push(`skip, safe ${wire.driver.ownerHandoffSafe()}`);
        return { ok: true };
      }),
    });
    await wire.ready(choices);
    expect(wire.driver.ownerHandoffSafe()).toBe(true);
    const request = wire.client.request;
    vi.spyOn(wire.client, "request").mockImplementation((name, ...rest) => {
      passed.push(name.slice("release.update.".length));
      return request(name, ...rest);
    });
    await wire.effect({ effect: "1", kind: "skip", buildId: hex("a") });
    expect(passed).toStrictEqual([
      "skip, safe false",
      "status",
      "next",
      "answer",
    ]);
    passed.length = 0;
    await wire.answered("1");
    expect(passed).toStrictEqual(["status"]);
    passed.length = 0;
    await wire.effect({ effect: "2", kind: "publish", view: offered });
    expect(passed).toStrictEqual([
      "publish, safe false",
      "answer",
      "status",
      "next",
    ]);
  });

  it("keeps a published view over an older answer of what Go shows", async () => {
    const wire = pipe();
    await wire.ready(choices);
    wire.silent = true;
    void wire.driver.check(true);
    (await wire.take("check")).reply(ok());
    await settle();
    const asked = wire.log.filter((item) => item.method === "status").at(-1)!;
    await wire.publish("1", offered);
    asked.reply(ok(atRest(choices)));
    await settle();
    expect(wire.driver.snapshot()).toMatchObject(offered);
  });

  it("takes no rest seen before a move for the present one", async () => {
    const wire = pipe();
    await wire.ready(choices);
    wire.silent = true;
    void wire.driver.check(true);
    (await wire.take("check")).reply(ok());
    await settle();
    const asked = wire.log.filter((item) => item.method === "status").at(-1)!;
    // Another command came and went while that question was out.
    void wire.driver.check(true);
    (await wire.take("check")).reply(ok());
    await settle();
    asked.reply(ok(atRest(choices)));
    await settle();
    expect(wire.driver.ownerHandoffSafe()).toBe(false);
    expect(wire.sent("status").at(-1)).not.toBe(asked);
    wire
      .sent("status")
      .at(-1)!
      .reply(ok(atRest(choices)));
    await settle();
    expect(wire.driver.ownerHandoffSafe()).toBe(true);
  });

  it("ends where Go says that its updater is lost", async () => {
    const wire = pipe();
    await wire.ready(choices);
    wire.state = atRest({ ...choices, lost: true });
    void wire.driver.check(true).catch(() => undefined);
    (await wire.take("check")).reply(ok());
    await settle();
    expect(wire.driver.snapshot()).toMatchObject(restart);
  });

  it("ends a pending command once Go is twice seen at rest, half a second apart", async () => {
    const wire = pipe();
    await wire.ready(choices);
    let ended = false;
    void wire.driver.check(true).then(() => {
      ended = true;
    });
    const before = wire.sent("status").length;
    (await wire.take("check")).reply(commandPending);
    await settle();
    expect(wire.sent("status")).toHaveLength(before + 1);
    await vi.advanceTimersByTimeAsync(499);
    await settle();
    expect(ended).toBe(false);
    expect(wire.sent("status")).toHaveLength(before + 1);
    await vi.advanceTimersByTimeAsync(1);
    await settle();
    expect(ended).toBe(true);
    // The second rest, and what Go shows after the command.
    expect(wire.sent("status")).toHaveLength(before + 3);
  });

  it("asks five times for effects of an updater that is not open yet", async () => {
    const wire = pipe();
    void wire.driver.initialize();
    for (let refusal = 1; refusal < 5; refusal++) {
      (await wire.take("next")).reply(notOpen);
      await settle();
      expect(wire.sent("next")).toHaveLength(refusal);
      await vi.advanceTimersByTimeAsync(50);
    }
    expect(wire.driver.snapshot()).toMatchObject({ phase: "idle" });
    (await wire.take("next")).reply(notOpen);
    await settle();
    expect(wire.driver.snapshot()).toMatchObject(restart);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(wire.sent("next")).toHaveLength(5);
  });

  it("takes the end of Go's effects after a close for no loss", async () => {
    const wire = pipe();
    await wire.ready({ ...choices, view: offered });
    const next = await wire.take("next");
    const closing = wire.driver.close();
    next.reply(closedThere);
    (await wire.take("close")).reply(ok());
    await closing;
    expect(wire.driver.snapshot()).toMatchObject(offered);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });
});
