import { expect, it, vi } from "vitest";
import type { LiveRoute } from "../surface/live";
import { RouteTurns, type RouteTurnsPorts } from "./turns";

const HOME = "https://chatgpt.com/";
const liveRoute = (over: object = {}, options: object = {}) =>
  ({
    options: {
      homeUrl: HOME,
      initialUrl: HOME,
      e2eOrigin: null,
      parent: () => null,
      ...options,
    },
    surface: () => null,
    owns: () => true,
    loaded: () => true,
    loadFailed: () => false,
    awaitingCommit: () => false,
    documentGeneration: () => 1,
    physicalGeneration: () => 1,
    disposing: () => false,
    ...over,
  }) as unknown as LiveRoute;

function turnsOf(open: () => Promise<unknown>, ports: object = {}) {
  const vacate = vi.fn();
  const turns = new RouteTurns({
    live: liveRoute(),
    activity: { running: () => null, start: () => {}, record: () => {} },
    captureTarget: () => () => true,
    vacate,
    taskInFlight: () => false,
    occupy: () => {},
    open,
    ...ports,
  } as unknown as RouteTurnsPorts);
  const run = () =>
    turns.run({
      prompt: "hello",
      attachments: [],
      observer: {},
      profile: "ordinary",
      appTarget: undefined,
    });
  return { turns, run, vacate };
}

it("gives every turn an epoch of its own and vacates the route after it", async () => {
  const h = turnsOf(async () => ({ status: "unreachable" }));
  expect(h.turns.epoch()).toBe(0);
  await h.run();
  await h.run();
  expect(h.turns.epoch()).toBe(2);
  expect(h.vacate).toHaveBeenCalledTimes(2);
});

it("reports a Cancel of an unsent turn, whatever the turn failed of", async () => {
  let opened: (result: unknown) => void = () => {};
  const h = turnsOf(() => new Promise((resolve) => (opened = resolve)));
  const result = h.run();
  const cancelled = h.turns.cancel(1);
  opened({ status: "unreachable" });
  await expect(result).resolves.toMatchObject({
    state: "failed_before_submit",
    code: "CHATGPT_TASK_CANCELLED",
  });
  await cancelled;
});

it("reports a manual cancellation while the preparation probe is pending", async () => {
  const page = {
    isDestroyed: () => false,
    webContents: { getURL: () => HOME },
  };
  let answer!: (result: unknown) => void;
  const probe = new Promise<unknown>((resolve) => (answer = resolve));
  const runScript = vi.fn(() => probe);
  const h = turnsOf(async () => ({ status: "opened" }), {
    live: liveRoute({ surface: () => page }),
    observe: async () => ({ state: "authenticated" }),
    runScript,
  });
  const onCheckPhase = vi.fn();
  const onDispatchIntent = vi.fn();
  const run = () =>
    h.turns.run({
      prompt: "check",
      attachments: [],
      observer: {
        manualDeepTest: true,
        manualSubmissionOnly: true,
        onCheckPhase,
        onDispatchIntent,
      },
      profile: "ordinary",
      appTarget: { name: "Farol" },
    });
  const pending = run();
  await vi.waitFor(() => expect(runScript).toHaveBeenCalledOnce());
  const cancelled = h.turns.cancel(1);
  answer({ running: true });
  await expect(pending).resolves.toMatchObject({
    state: "failed_before_submit",
    code: "CHATGPT_TASK_CANCELLED",
    deltaCount: 0,
    observedCharacters: 0,
  });
  expect(onCheckPhase).toHaveBeenCalledExactlyOnceWith("not_attempted");
  expect(onDispatchIntent).not.toHaveBeenCalled();
  await cancelled;
  await expect(run()).resolves.toMatchObject({
    code: "CHATGPT_TASK_IN_PROGRESS",
  });
  expect(h.turns.epoch()).toBe(2);
});

it("holds the Send of the current epoch alone, until the release", () => {
  const { turns } = turnsOf(async () => ({}));
  const holds = () =>
    (Reflect.get(turns, "heldSends") as Map<unknown, unknown>).size;
  turns.hold(7)();
  expect(holds()).toBe(0);
  const release = turns.hold(0);
  expect(holds()).toBe(1);
  release();
  expect(holds()).toBe(0);
});
