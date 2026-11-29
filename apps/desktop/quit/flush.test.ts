import { describe, expect, it, vi } from "vitest";

import { createStorageFlush } from "./flush";

describe("storage flush before a hard exit", () => {
  it("flushes storage and cookies of every distinct partition", async () => {
    const calls: string[] = [];
    const flush = createStorageFlush({
      partitions: () => ["persist:a", "persist:b", "persist:a"],
      sessionFor: (name) => ({
        flushStorageData: () => void calls.push(`storage:${name}`),
        cookies: {
          flushStore: async () => void calls.push(`cookies:${name}`),
        },
      }),
    });
    await flush();
    expect(calls.sort()).toEqual([
      "cookies:persist:a",
      "cookies:persist:b",
      "storage:persist:a",
      "storage:persist:b",
    ]);
  });

  it("survives a partition that throws or rejects and still flushes the rest", async () => {
    const calls: string[] = [];
    const flush = createStorageFlush({
      partitions: () => ["bad-sync", "bad-async", "good"],
      sessionFor: (name) => {
        if (name === "bad-sync") throw new Error("x");
        return {
          flushStorageData: () => void calls.push(`storage:${name}`),
          cookies: {
            flushStore: () =>
              name === "bad-async"
                ? Promise.reject(new Error("y"))
                : Promise.resolve(void calls.push(`cookies:${name}`)),
          },
        };
      },
    });
    await expect(flush()).resolves.toBeUndefined();
    expect(calls).toContain("cookies:good");
  });

  it("may never settle when Chromium never answers; callers bound it", () => {
    vi.useFakeTimers();
    try {
      let settled = false;
      void createStorageFlush({
        partitions: () => ["p"],
        sessionFor: () => ({
          flushStorageData: () => undefined,
          cookies: { flushStore: () => new Promise<void>(() => {}) },
        }),
      })().then(() => (settled = true));
      vi.advanceTimersByTime(60_000);
      expect(settled).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });
});
