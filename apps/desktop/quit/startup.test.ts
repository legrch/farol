import { describe, expect, it, vi } from "vitest";
import { createSequence } from "../host/startup/sequence";
import { prepareAfterStartup } from "./startup";

describe("preparation after startup", () => {
  it("continues at once without a step in flight", () => {
    const startup = createSequence(() => false);
    return expect(prepareAfterStartup(startup)()).resolves.toBeUndefined();
  });

  it.each(["ends", "fails"])(
    "waits until the step in flight %s",
    async (outcome) => {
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
      const done = vi.fn();
      const prepared = prepareAfterStartup(startup)().then((value) => {
        done();
        return value;
      });
      for (let turn = 0; turn < 5; turn += 1) await Promise.resolve();
      expect(done).not.toHaveBeenCalled();
      settle();
      await expect(prepared).resolves.toBeUndefined();
    },
  );
});
