import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  choices,
  hex,
  ok,
  outcome,
  pipe,
  type Request,
  settle,
} from "../../../../tests/support/update-pipe";
import { RequestNotSentError } from "../../bridge/errors.ts";

const refusedForBackpressure = outcome({
  status: "unavailable",
  code: "handler_backpressure",
});

describe("a request of the update driver to the engine", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("keeps every wire deadline within 15 s and waits longer for the reply", async () => {
    const wire = pipe();
    await wire.ready(choices);
    void wire.driver.download("legacy");
    await settle();
    for (const request of wire.log) {
      expect(request.timeoutMs).toBeLessThanOrEqual(30_000);
      if (request.body.deadlineMillis === undefined) continue;
      const wait = Number(request.body.deadlineMillis) - Date.now();
      expect(wait).toBeLessThanOrEqual(15_000);
      expect(request.timeoutMs).toBeGreaterThan(wait);
    }
  });

  it("keeps asking for effects through backpressure", async () => {
    const skip = vi.fn(async () => ({ ok: true }));
    const wire = pipe({ skip });
    await wire.ready(choices);
    for (let refusal = 0; refusal < 10; refusal++) {
      (await wire.take("next")).reply(refusedForBackpressure);
      await vi.advanceTimersByTimeAsync(1_000);
    }
    await wire.effect({ effect: "1", kind: "skip", buildId: hex("a") });
    expect(skip).toHaveBeenCalledTimes(1);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  // Go refuses a deadline that has passed or lies further than 15 s ahead, so
  // an attempt that reused the first one would end the driver.
  it("gives each attempt after backpressure its own deadline", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const inTime = (request: Request) => {
      const wait = Number(request.body.deadlineMillis) - Date.now();
      return wait > 0 && wait <= 15_000;
    };
    for (const started = Date.now(); Date.now() - started <= 14_000;) {
      const request = await wire.take("next");
      request.reply(
        inTime(request)
          ? outcome({ status: "unavailable", code: "handler_backpressure" })
          : outcome({ status: "refused", code: "invalid_request" }),
      );
      await vi.advanceTimersByTimeAsync(1_000);
    }
    expect(inTime(await wire.take("next"))).toBe(true);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  it("keeps sending an answer through backpressure", async () => {
    const wire = pipe({ skip: vi.fn(async () => ({ ok: true })) });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "skip", buildId: hex("a") });
    for (let refusal = 0; refusal < 10; refusal++) {
      (await wire.take("answer")).reply(refusedForBackpressure);
      await vi.advanceTimersByTimeAsync(1_000);
    }
    await wire.answered("1");
    expect(wire.sent("answer")).toHaveLength(11);
    expect(wire.ports.skip).toHaveBeenCalledTimes(1);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  it("stops asking through backpressure once it has closed", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const next = await wire.take("next");
    const closing = wire.driver.close();
    (await wire.take("close")).reply(ok());
    await closing;
    next.reply(refusedForBackpressure);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(wire.sent("next")).toHaveLength(1);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  it.each([
    outcome({ status: "unavailable", code: "handler_backpressure" }),
    new RequestNotSentError("backpressure"),
  ])("sends a command refused for backpressure again, %#", async (refusal) => {
    const wire = pipe();
    await wire.ready(choices);
    const refuse = async () => {
      const request = await wire.take("download");
      if (refusal instanceof Error) request.fail(refusal);
      else request.reply(refusal);
      await vi.advanceTimersByTimeAsync(1_000);
    };
    void wire.driver.download("legacy");
    await refuse();
    await refuse();
    (await wire.take("download")).reply(ok());
    await settle();
    expect(wire.sent("download")).toHaveLength(3);

    let ended = false;
    void wire.driver.download("legacy").then(() => {
      ended = true;
    });
    for (let attempt = 0; attempt < 5; attempt++) await refuse();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(ended).toBe(true);
    expect(wire.sent("download")).toHaveLength(8);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  it("waits longer after each refusal for backpressure, and gives a command up after five", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const running = wire.driver.check(true);
    for (const wait of [50, 100, 150, 200]) {
      const sent = wire.sent("check").length;
      (await wire.take("check")).reply(refusedForBackpressure);
      await settle();
      await vi.advanceTimersByTimeAsync(wait - 1);
      expect(wire.sent("check")).toHaveLength(sent);
      await vi.advanceTimersByTimeAsync(1);
      expect(wire.sent("check")).toHaveLength(sent + 1);
    }
    (await wire.take("check")).reply(refusedForBackpressure);
    await running;
    expect(wire.sent("check")).toHaveLength(5);
    // One request asked five times, not five commands.
    const ids = wire.sent("check").map((item) => item.operationId);
    expect(ids[0]).toEqual(expect.any(String));
    expect(new Set(ids).size).toBe(1);
  });
});
