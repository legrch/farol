import { afterEach, expect, it, vi } from "vitest";
import { monotonicClock } from "./clock";

afterEach(() => vi.useRealTimers());

it("calls back after the wait, and not once it is released", () => {
  vi.useFakeTimers();
  const kept = vi.fn();
  const released = vi.fn();
  monotonicClock.after(kept, 10);
  monotonicClock.after(released, 10)();
  vi.advanceTimersByTime(10);
  expect(kept).toHaveBeenCalledOnce();
  expect(released).not.toHaveBeenCalled();
});

it("does not move with the wall clock", () => {
  const before = monotonicClock.now();
  vi.useFakeTimers({ toFake: ["Date"], now: 0 });
  expect(monotonicClock.now()).toBeGreaterThanOrEqual(before);
});
