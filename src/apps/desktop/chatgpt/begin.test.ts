import { expect, it, vi } from "vitest";
import { beginTurn, type TurnCall, type TurnRoute } from "./begin";

function begun(observe: () => Promise<unknown> = async () => ({})) {
  const steps: string[] = [];
  let generation = 0;
  const route = {
    options: { e2eOrigin: null, taskTimeoutMs: 20 },
    occupy: () => steps.push("occupy"),
    enter: () => {
      steps.push("enter");
      return {
        active: { epoch: 1, dispatched: false },
        generation: ++generation,
      };
    },
    observationGeneration: () => generation,
    observe,
    readiness: { invalidate: () => steps.push("invalidate") },
    runScript: vi.fn(async () => "answer"),
  };
  const call = {
    prompt: "hello",
    attachments: [],
    observer: {},
    profile: "ordinary",
    appTarget: undefined,
    local: { cancelled: false },
  } satisfies TurnCall;
  const turn = beginTurn(route as unknown as TurnRoute, call, undefined);
  return { turn, steps, route, supersede: () => (generation += 1) };
}

it("takes the route before it names the turn", () => {
  expect(begun().steps).toEqual(["occupy", "enter"]);
});

it("is over once another observation has begun", () => {
  const { turn, supersede } = begun();
  expect(() => turn.throwIfCancelled()).not.toThrow();
  supersede();
  expect(turn.superseded()).toBe(true);
  expect(() => turn.throwIfCancelled()).toThrow("CHATGPT_TASK_CANCELLED");
});

it("fences every script with its own generation and deadline", async () => {
  const { turn, route } = begun();
  const contents = {} as never;
  await expect(turn.execute(contents, "script")).resolves.toBe("answer");
  expect(route.runScript).toHaveBeenCalledWith(
    contents,
    "script",
    true,
    turn.deadline,
    1,
    false,
    undefined,
  );
});

it("gives up a readiness read at the deadline, and what it may still answer", async () => {
  const { turn, steps } = begun(() => new Promise(() => {}));
  await expect(turn.observeReadiness()).rejects.toThrow(
    "ChatGPT task deadline exceeded",
  );
  expect(steps.at(-1)).toBe("invalidate");
});
