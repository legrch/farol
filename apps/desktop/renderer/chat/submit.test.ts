import { expect, it, vi } from "vitest";
import { submit } from "./submit";

it.each(["pending", "applied", "refused", "unknown"] as const)(
  "dispatches immediately and preserves the %s reply",
  async (state) => {
    const result = { id: "i", state, code: null };
    const dispatch = vi.fn(async () => result);
    const applied = vi.fn();
    const pending = submit(dispatch, applied);
    expect(dispatch).toHaveBeenCalledTimes(1);
    expect(await pending).toEqual({ kind: "answered", result });
    expect(applied).toHaveBeenCalledTimes(state === "applied" ? 1 : 0);
  },
);

it.each(["throws", "rejects"])(
  "reports loss without retry when dispatch %s",
  async (failure) => {
    const dispatch = vi.fn(() => {
      if (failure === "throws") throw new Error("lost");
      return Promise.reject(new Error("lost"));
    });
    expect(await submit(dispatch)).toEqual({ kind: "lost" });
    expect(dispatch).toHaveBeenCalledTimes(1);
  },
);
