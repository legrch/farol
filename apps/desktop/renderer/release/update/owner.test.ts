import { expect, it, vi } from "vitest";
import type { WindowController } from "../../../../../src/ui/renderer/controller";
import { initial } from "../../snapshot";
import { attachUpdatesOwner, projectUpdates } from "./owner";

it("allows nothing on the update while a command's outcome is unknown", () => {
  const projection = projectUpdates({
    ...initial,
    status: "current",
    update: { phase: "available", version: "1.0.0", deferred: false },
    intents: { "update-notice": { id: "n", state: "unknown", code: "X" } },
  });
  expect(projection.outcome).toBe("unknown");
  expect(projection.allowed).toMatchObject({
    download: false,
    skip: false,
    later: false,
    recovery: true,
  });
});

it("publishes on attach and stops with its detach", () => {
  const unsubscribe = vi.fn();
  const stop = vi.fn();
  const publishUpdates = vi.fn();
  const detach = attachUpdatesOwner(
    {
      getSnapshot: () => initial,
      subscribe: () => unsubscribe,
    } as unknown as WindowController,
    { publishUpdates, onUpdatesCommand: () => stop },
  );
  expect(publishUpdates).toHaveBeenCalledTimes(1);
  detach();
  expect(unsubscribe).toHaveBeenCalledTimes(1);
  expect(stop).toHaveBeenCalledTimes(1);
});
