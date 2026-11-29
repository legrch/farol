import { describe, expect, it, vi } from "vitest";

import { createStorageFlush } from "./flush";

const settle = async () => {
  for (let i = 0; i < 20; i++) await Promise.resolve();
};

function fake(name: string, calls: string[]) {
  return {
    flushStorageData: () => void calls.push(`storage:${name}`),
    cookies: {
      flushStore: async () => void calls.push(`cookies:${name}`),
    },
  };
}

describe("storage flush before a hard exit", () => {
  it("flushes storage and cookies of every distinct session, the default one included", async () => {
    const calls: string[] = [];
    const defaults = fake("default", calls);
    const flush = createStorageFlush({
      sessions: () => [
        () => defaults,
        () => fake("chatgpt", calls),
        () => defaults,
      ],
    });
    await flush();
    expect(calls.sort()).toEqual([
      "cookies:chatgpt",
      "cookies:default",
      "storage:chatgpt",
      "storage:default",
    ]);
  });

  it("survives a session that throws or rejects and still flushes the rest", async () => {
    const calls: string[] = [];
    const flush = createStorageFlush({
      sessions: () => [
        () => ({
          flushStorageData: () => {
            throw new Error("x");
          },
          cookies: { flushStore: () => Promise.resolve() },
        }),
        () => ({
          flushStorageData: () => undefined,
          cookies: { flushStore: () => Promise.reject(new Error("y")) },
        }),
        () => fake("good", calls),
      ],
    });
    await expect(flush()).resolves.toBeUndefined();
    expect(calls).toContain("cookies:good");
  });

  it("stays pending while Chromium never answers; callers bound it", async () => {
    vi.useFakeTimers();
    try {
      let settled = false;
      void createStorageFlush({
        sessions: () => [
          () => ({
            flushStorageData: () => undefined,
            cookies: { flushStore: () => new Promise<void>(() => {}) },
          }),
        ],
      })().then(() => (settled = true));
      await vi.advanceTimersByTimeAsync(60_000);
      await settle();
      expect(settled).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  it("settles once every flush answered", async () => {
    let settled = false;
    void createStorageFlush({
      sessions: () => [() => fake("a", [])],
    })().then(() => (settled = true));
    await settle();
    expect(settled).toBe(true);
  });

  it("one request throwing never skips the other for the same session", async () => {
    const calls: string[] = [];
    const flush = createStorageFlush({
      sessions: () => [
        () => ({
          flushStorageData: () => {
            throw new Error("storage flush failed");
          },
          cookies: {
            flushStore: async () => void calls.push("cookies:storage-throws"),
          },
        }),
        () => ({
          flushStorageData: () => void calls.push("storage:cookies-throws"),
          get cookies(): never {
            throw new Error("cookies unavailable");
          },
        }),
      ],
    });
    await expect(flush()).resolves.toBeUndefined();
    expect(calls.sort()).toEqual([
      "cookies:storage-throws",
      "storage:cookies-throws",
    ]);
  });

  it("a lookup that throws skips only that session: default and ChatGPT are still flushed", async () => {
    const calls: string[] = [];
    const flush = createStorageFlush({
      sessions: () => [
        () => fake("default", calls),
        () => fake("chatgpt", calls),
        () => {
          throw new Error("runtime partition lookup failed");
        },
      ],
    });
    await expect(flush()).resolves.toBeUndefined();
    expect(calls.sort()).toEqual([
      "cookies:chatgpt",
      "cookies:default",
      "storage:chatgpt",
      "storage:default",
    ]);
  });
});
