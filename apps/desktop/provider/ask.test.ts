import { afterEach, describe, expect, it, vi } from "vitest";

import { ANSWER_MS, ask } from "./ask";

describe("a question to the turn owner", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("passes an answer on", async () => {
    await expect(ask(Promise.resolve("yes"))).resolves.toEqual({
      lost: false,
      value: "yes",
    });
  });

  it("loses a rejected answer, whatever it says", async () => {
    await expect(
      ask(Promise.reject(new Error("FAROL_PROVIDER_BUSY"))),
    ).resolves.toEqual({ lost: true });
  });

  it("loses an answer that misses its deadline, and ignores it if it comes", async () => {
    vi.useFakeTimers();
    let answer!: (value: string) => void;
    let outcome: unknown = null;
    const asked = ask(
      new Promise<string>((resolve) => {
        answer = resolve;
      }),
    ).then((value) => {
      outcome = value;
    });

    await vi.advanceTimersByTimeAsync(ANSWER_MS - 1);
    expect(outcome).toBeNull();
    await vi.advanceTimersByTimeAsync(1);
    answer("late");
    await asked;

    expect(outcome).toEqual({ lost: true });
  });
});
