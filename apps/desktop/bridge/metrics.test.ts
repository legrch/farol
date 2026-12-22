import { describe, expect, it, vi } from "vitest";
import {
  qualificationMetrics,
  type QualificationObservation,
} from "./metrics.ts";

function observed(deadline = 100, readerLimit = 1) {
  const seen: QualificationObservation[] = [];
  const metrics = qualificationMetrics(
    "core-resources",
    deadline,
    (value) => seen.push(value),
    readerLimit,
  );
  return { metrics, seen };
}

describe("qualification metrics", () => {
  it("publishes begin then the counted end as frozen content-free facts", async () => {
    const { metrics, seen } = observed();
    metrics.file();
    metrics.entry();
    metrics.entry();
    metrics.bytes(5);
    await metrics.time("read", async () => 1);
    await metrics.time("stat", async () => 1);
    await metrics.time("recheck", async () => 1);
    await metrics.time("hash", async () => 1);
    metrics.finish("refused");
    expect(seen.map((value) => [value.event, value.result])).toEqual([
      ["begin", "pending"],
      ["end", "refused"],
    ]);
    expect(seen[1]).toMatchObject({
      deadlineMs: 100,
      files: 1,
      entries: 2,
      bytes: 5,
      readCalls: 1,
      statCalls: 2,
    });
    expect(Object.isFrozen(seen[1])).toBe(true);
  });

  it("counts failed work and clamps reported durations", async () => {
    const { metrics, seen } = observed();
    await expect(
      metrics.time("read", () => Promise.reject(new Error("private"))),
    ).rejects.toThrow("private");
    metrics.duration("open", -5);
    metrics.duration("open", Number.NaN);
    metrics.duration("setup", 7);
    metrics.finish("passed");
    expect(seen[1]).toMatchObject({ readCalls: 1, openMs: 0, setupMs: 7 });
  });

  it("reports an unmeasured remainder only for serial work", () => {
    const serial = observed(Number.POSITIVE_INFINITY);
    serial.metrics.finish("passed");
    expect(serial.seen[1]!.deadlineMs).toBeNull();
    expect(serial.seen[1]!.otherMs).not.toBeNull();
    const parallel = observed(1, 4);
    parallel.metrics.finish("passed");
    expect(parallel.seen[1]).toMatchObject({ otherMs: null, readerLimit: 4 });
  });

  it("never lets a failing sink or a missing one change the work", async () => {
    const sink = vi.fn(() => {
      throw new Error("sink");
    });
    const metrics = qualificationMetrics("shell-runtime", 1, sink);
    expect(() => metrics.finish("passed")).not.toThrow();
    expect(sink).toHaveBeenCalledTimes(2);
    const silent = qualificationMetrics("shell-runtime", 1);
    expect(silent.sync("read", () => 2)).toBe(2);
    await expect(silent.time("read", async () => 3)).resolves.toBe(3);
  });
});
