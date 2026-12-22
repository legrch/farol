import { describe, expect, it, vi } from "vitest";
import { createSequence } from "../host/sequence";
import { prepareAfterStartup } from "./startup";

const context = { deadlineAt: 10_000, canStartEffect: () => true };

describe("preparation after startup", () => {
  it("calls the original preparation at once without a step in flight", () => {
    const prepare = vi.fn(async () => ({ status: "skipped" as const }));
    const startup = createSequence(() => false);
    void prepareAfterStartup(startup, prepare)(context);
    expect(prepare).toHaveBeenCalledExactlyOnceWith(context);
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
      const prepared = prepareAfterStartup(startup, prepare)(context);
      for (let turn = 0; turn < 5; turn += 1) await Promise.resolve();
      expect(prepare).not.toHaveBeenCalled();
      settle();
      await expect(prepared).resolves.toEqual({ status: "accepted" });
      expect(prepare).toHaveBeenCalledExactlyOnceWith(context);
    },
  );
});
