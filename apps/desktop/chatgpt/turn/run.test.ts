import { expect, it, vi } from "vitest";
import type { TurnCall, TurnRoute } from "./begin";
import { runTurn } from "./run";

const active = { epoch: 1, dispatched: false };
const running = (over: object = {}, call: object = {}) => {
  const route = {
    options: { e2eOrigin: null },
    taskInFlight: () => false,
    occupy: vi.fn(),
    enter: () => ({ active, generation: 1 }),
    leave: vi.fn(),
    observationGeneration: () => 1,
    open: vi.fn(async () => ({ status: "unreachable" })),
    ...over,
  };
  const local = { cancelled: false };
  const result = runTurn(
    route as unknown as TurnRoute,
    {
      prompt: "hello",
      attachments: [],
      observer: {},
      profile: "ordinary",
      appTarget: undefined,
      local,
      ...call,
    } as TurnCall,
  );
  return { route, local, result };
};

it.each([
  ["a task is in flight", { taskInFlight: () => true }, {}],
  ["the app has no usable name", {}, { appTarget: { name: " " } }],
])("takes nothing while %s", async (_, over, call) => {
  const h = running(over, call);
  await expect(h.result).resolves.toMatchObject({
    state: "failed_before_submit",
  });
  expect(h.route.occupy).not.toHaveBeenCalled();
  expect(h.route.leave).not.toHaveBeenCalled();
});

it.each([
  ["a refusal", async () => ({ status: "unreachable" })],
  ["a throw", async () => Promise.reject(new Error("gone"))],
])("gives the route back after %s", async (_, open) => {
  const h = running({ open });
  await expect(h.result).resolves.toMatchObject({
    state: "failed_before_submit",
  });
  expect(h.route.leave).toHaveBeenCalledExactlyOnceWith(active, h.local);
});

it("gives a manual check the phase and the observation of a throw", async () => {
  const step = vi.fn();
  const h = running(
    {
      open: async () => {
        throw new Error("gone");
      },
    },
    {
      observer: {
        manualDeepTest: true,
        manualSubmissionOnly: true,
        onCheckPhase: step,
      },
      appTarget: { name: "Farol" },
    },
  );
  await expect(h.result).rejects.toMatchObject({
    facts: {
      phase: "not_attempted",
      documentChanged: false,
      notDispatched: false,
    },
  });
  expect(step).toHaveBeenCalledExactlyOnceWith("not_attempted");
  expect(h.route.leave).toHaveBeenCalledOnce();
});
