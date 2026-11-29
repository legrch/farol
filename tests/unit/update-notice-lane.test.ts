import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createNoticeLane } from "../../src/apps/desktop/installed-update-runtime";

const never = <T>(): Promise<T> => new Promise<T>(() => undefined);

describe("update notice lane", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("rejects a stalled operation at the bound and fences the lane as unknown", async () => {
    const lane = createNoticeLane(5_000);
    const stalled = lane.serialize(() => never<string>(), "blocked");
    const outcome = stalled.then(
      () => "resolved",
      (error: Error) => error.message,
    );
    await vi.advanceTimersByTimeAsync(4_999);
    expect(lane.outcomeUnknown).toBe(false);
    await vi.advanceTimersByTimeAsync(2);
    await expect(outcome).resolves.toBe("notice operation timed out");
    expect(lane.outcomeUnknown).toBe(true);
  });

  it("never executes operations queued behind a stalled one, and keeps settling", async () => {
    const lane = createNoticeLane(5_000);
    const behind = vi.fn(async () => "ran");
    void lane.serialize(() => never<string>(), "blocked").catch(() => "x");
    const queued = lane.serialize(behind, "blocked");
    const later = lane.serialize(behind, "blocked");
    await vi.advanceTimersByTimeAsync(5_001);
    await expect(queued).resolves.toBe("blocked");
    await expect(later).resolves.toBe("blocked");
    expect(behind).not.toHaveBeenCalled();
  });

  it("fences after a failed operation exactly as before and rethrows it", async () => {
    const lane = createNoticeLane(5_000);
    await expect(
      lane.serialize(async () => {
        throw new Error("write failed");
      }, "blocked"),
    ).rejects.toThrow("write failed");
    const next = vi.fn(async () => "ran");
    await expect(lane.serialize(next, "blocked")).resolves.toBe("blocked");
    expect(next).not.toHaveBeenCalled();
  });

  it("serializes healthy operations without fencing", async () => {
    const lane = createNoticeLane(5_000);
    const order: number[] = [];
    const a = lane.serialize(async () => {
      await Promise.resolve();
      order.push(1);
      return "a";
    }, "blocked");
    const b = lane.serialize(async () => {
      order.push(2);
      return "b";
    }, "blocked");
    await expect(Promise.all([a, b])).resolves.toEqual(["a", "b"]);
    expect(order).toEqual([1, 2]);
    expect(lane.outcomeUnknown).toBe(false);
  });
});
