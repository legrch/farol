import { afterEach, expect, it, vi } from "vitest";
import { watchLog } from "./watch";

afterEach(() => vi.useRealTimers());

it("reads at once, every 1.5 seconds and no more once stopped", async () => {
  vi.useFakeTimers();
  const operations = vi.fn(async () => ({}));
  const stop = watchLog({ operations }, () => false, vi.fn());
  expect(operations).toHaveBeenCalledTimes(1);
  await vi.advanceTimersByTimeAsync(1500);
  expect(operations).toHaveBeenCalledTimes(2);
  stop();
  await vi.advanceTimersByTimeAsync(3000);
  document.dispatchEvent(new Event("visibilitychange"));
  expect(operations).toHaveBeenCalledTimes(2);
});
