import { expect, it } from "vitest";
import type { LiveRoute } from "./live";
import { createPhysicalView, type PhysicalPorts } from "./physical";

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

const session = {} as never;
const page = (url: string, over: object = {}) => ({
  isDestroyed: () => false,
  webContents: {
    id: 7,
    session,
    getURL: () => url,
    isDestroyed: () => false,
    ...over,
  },
});
const view = (surface: () => unknown, over: Partial<PhysicalPorts> = {}) =>
  createPhysicalView({
    live: liveRoute({ surface }),
    session: () => session,
    dispose: () => {},
    ...over,
  });

it("binds the home page and a saved conversation", () => {
  expect(view(() => page(HOME)).snapshot()?.binding).toMatchObject({
    phase: "home",
    conversationId: null,
  });
  expect(
    view(() => page(`${HOME}c/mine-0001`)).snapshot()?.binding,
  ).toMatchObject({
    phase: "conversation",
    conversationId: "mine-0001",
  });
});

it("counts a view once, and another window as another view", () => {
  let surface = page(HOME);
  const physical = view(() => surface);
  const generation = () => physical.snapshot()?.binding.viewGeneration;
  expect([generation(), generation()]).toEqual([1, 1]);
  surface = page(HOME);
  expect(generation()).toBe(2);
});

it.each([
  ["a page elsewhere", () => page("https://example.com/"), {}],
  ["an address that is no conversation", () => page(`${HOME}gpts`), {}],
  ["a page of another session", () => page(HOME, { session: {} }), {}],
  ["a route without a session", () => page(HOME), { session: () => null }],
])("holds nothing of %s", (_, surface, over) => {
  expect(view(surface, over).snapshot()).toBeNull();
});
