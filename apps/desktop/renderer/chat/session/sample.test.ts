import { expect, it, vi } from "vitest";
import { snapshot } from "../../../../../tests/renderer/adopt-fixture";
import type { SignInPorts } from "./observation";
import { createSample } from "./sample";

it("retires a read during pending publication before it can reach the bridge", () => {
  let state = snapshot({ runtime: "ready" });
  const configure = vi.fn();
  const settled = vi.fn();
  const set = vi.fn<SignInPorts["timers"]["set"]>();
  const sample = createSample(
    {
      snapshot: () => state,
      patch: (change) => {
        state = { ...state, ...change };
        sample.retire();
      },
      lifecycle: { disposed: () => false, booting: () => false },
      timers: { set, clear: clearTimeout, now: () => 10 },
      api: { configure },
    },
    () => true,
    settled,
  );
  sample.observe();
  expect(state.signInObservation?.pending).toBe(true);
  expect(sample.generation()).toBe(2);
  expect(set).not.toHaveBeenCalled();
  expect(configure).not.toHaveBeenCalled();
  expect(settled).not.toHaveBeenCalled();
});
