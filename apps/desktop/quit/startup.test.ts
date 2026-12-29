import { describe, expect, it, vi } from "vitest";
import { createSequence } from "../host/startup/sequence";
import { prepareAfterStartup } from "./startup";

const context = { deadlineAt: 10_000, canStartEffect: () => true };

describe("preparation after startup", () => {
  it("calls the original preparation at once without a step in flight", () => {
    const prepare = vi.fn(async () => ({ status: "skipped" as const }));
    const startup = createSequence(() => false);
    const begin = vi.fn();
    void prepareAfterStartup(startup, prepare, begin)(context);
    expect(prepare).toHaveBeenCalledExactlyOnceWith(context);
    expect(begin).toHaveBeenCalledExactlyOnceWith();
    expect(begin.mock.invocationCallOrder[0]).toBeLessThan(
      prepare.mock.invocationCallOrder[0]!,
    );
  });

  it.each(["ends", "fails"])(
    "holds the original preparation until the step in flight %s",
    async (outcome) => {
      const prepare = vi.fn(async () => ({ status: "accepted" as const }));
      const startup = createSequence(() => true);
      let settle!: () => void;
      const run = startup.run(
        () =>
          new Promise<void>((resolve, reject) => {
            settle =
              outcome === "ends" ? resolve : () => reject(new Error("failed"));
          }),
      );
      void run.catch(() => undefined);
      const begin = vi.fn();
      const prepared = prepareAfterStartup(startup, prepare, begin)(context);
      for (let turn = 0; turn < 5; turn += 1) await Promise.resolve();
      expect(prepare).not.toHaveBeenCalled();
      expect(begin).not.toHaveBeenCalled();
      settle();
      await expect(prepared).resolves.toEqual({ status: "accepted" });
      expect(prepare).toHaveBeenCalledExactlyOnceWith(context);
      expect(begin).toHaveBeenCalledOnce();
    },
  );
});
