import { describe, expect, it, vi } from "vitest";
import { createCleanups } from "./cleanups";

function deferred() {
  let resolve!: () => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<void>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}

const outcome = (work: Promise<void>) => {
  const seen = vi.fn();
  void work.then(
    () => seen("resolved"),
    (error: Error) => seen(error.message),
  );
  return seen;
};
const turn = () => new Promise((resolve) => setImmediate(resolve));

describe("staged file cleanups", () => {
  it("is settled when nothing was ever tracked", async () => {
    await expect(createCleanups().settled()).resolves.toBeUndefined();
  });

  it("starts the cleanup at once and waits for every one outstanding", async () => {
    const cleanups = createCleanups();
    const first = deferred();
    const second = deferred();
    const start = vi.fn(() => first.promise);
    void cleanups.track(start);
    expect(start).toHaveBeenCalledOnce();
    const settled = outcome(cleanups.settled());
    // Tracked while the join already waits.
    void cleanups.track(() => second.promise);
    first.resolve();
    await turn();
    expect(settled).not.toHaveBeenCalled();
    second.resolve();
    await turn();
    expect(settled).toHaveBeenCalledWith("resolved");
  });

  it("gives the caller its failure and keeps it latched", async () => {
    const cleanups = createCleanups();
    await expect(
      cleanups.track(async () => {
        throw new Error("ATTACHMENT_STAGING_UNSAFE");
      }),
    ).rejects.toThrow("ATTACHMENT_STAGING_UNSAFE");
    await cleanups.track(async () => {});
    await expect(cleanups.settled()).rejects.toThrow(
      "quit_attachment_cleanup_unconfirmed",
    );
    await expect(cleanups.settled()).rejects.toThrow();
  });

  it("fails a join that was waiting, and counts a throw like a rejection", async () => {
    const cleanups = createCleanups();
    const pending = deferred();
    void cleanups.track(() => pending.promise).catch(() => {});
    const settled = outcome(cleanups.settled());
    pending.reject(new Error("late"));
    await turn();
    expect(settled).toHaveBeenCalledWith("quit_attachment_cleanup_unconfirmed");
    const thrown = createCleanups();
    void thrown
      .track(() => {
        throw new Error("sync");
      })
      .catch(() => {});
    await expect(thrown.settled()).rejects.toThrow();
  });
});
