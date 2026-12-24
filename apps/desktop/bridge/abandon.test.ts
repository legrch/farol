import { describe, expect, it } from "vitest";
import { StartAbandoned, unlessAbandoned } from "./abandon";

const never = new Promise<string>(() => {});

describe("work of a start that may be given up", () => {
  it("answers as it did without a signal or before it fires", async () => {
    const quit = new AbortController();
    await expect(
      unlessAbandoned(Promise.resolve("done"), undefined),
    ).resolves.toBe("done");
    await expect(
      unlessAbandoned(Promise.resolve("done"), quit.signal),
    ).resolves.toBe("done");
    const failure = new Error("refused");
    await expect(
      unlessAbandoned(Promise.reject(failure), quit.signal),
    ).rejects.toBe(failure);
  });

  it("ends at once when the start is given up, clean", async () => {
    const quit = new AbortController();
    const waiting = unlessAbandoned(never, quit.signal);
    quit.abort();
    await expect(waiting).rejects.toEqual(new StartAbandoned(true));
    await expect(unlessAbandoned(never, quit.signal)).rejects.toMatchObject({
      clean: true,
    });
  });
});
