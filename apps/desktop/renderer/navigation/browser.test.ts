import { expect, it, vi } from "vitest";
import { deferred } from "../../../../tests/renderer/fixture";
import type { Intent } from "../../../../src/ui/renderer/contract";
import { initial } from "../snapshot";
import { createStore } from "../window/store";
import { createBrowser } from "./browser";

function owner() {
  const store = createStore(
    { ...initial, destination: { ...initial.destination, area: "chatgpt" } },
    { consequences: [], published: () => {} },
  );
  const reply = deferred<unknown>();
  const api = {
    browserHistory: vi.fn(() => reply.promise),
    configure: vi.fn(async () => ({})),
    pageNotice: vi.fn(async () => null),
  };
  const signin = {
    resetReads: vi.fn(),
    invalidate: vi.fn(),
    observe: vi.fn(),
    scheduleReads: vi.fn(),
  };
  const world = { navigation: 0 };
  const browser = createBrowser({
    ...store,
    api,
    signin,
    booting: () => false,
    send: (_key, _payload, run) => run(),
    configure: vi.fn(async () => ({}) as Intent),
    navigationRevision: () => world.navigation,
  });
  return { store, api, signin, world, browser, reply };
}

it("reads sign-in of a page that has loaded, and of no other", () => {
  const { store, signin, browser } = owner();
  browser.adoptRoute({ state: "failed" });
  expect(signin.observe).not.toHaveBeenCalled();
  browser.adoptRoute({ state: "loaded" });
  expect(signin.observe).toHaveBeenCalledTimes(1);
  expect(store.snapshot().route).toBe("loaded");
  browser.adoptRoute("nothing");
  expect(browser.routeRevision()).toBe(2);
  expect(signin.invalidate).toHaveBeenCalledTimes(3);
});

it.each([
  [false, 1],
  [true, 0],
])("leaves the step it did not take (handled: %s)", async (handled, steps) => {
  const { browser, reply } = owner();
  const unhandled = vi.fn();
  expect(browser.travel(-1, unhandled)).toBe(true);
  reply.resolve({ taskId: "", back: false, forward: false, handled });
  await vi.waitFor(() => expect(unhandled).toHaveBeenCalledTimes(steps));
});

it("ignores the answer to a step the window has gone on from", async () => {
  const { store, world, browser, reply } = owner();
  const unhandled = vi.fn();
  browser.travel(1, unhandled);
  world.navigation++;
  reply.resolve({ taskId: "", back: true, forward: false, handled: false });
  await reply.promise;
  await Promise.resolve();
  expect(unhandled).not.toHaveBeenCalled();
  expect(store.snapshot().browserHistory).toBeUndefined();
});

it("asks nothing where the window shows no page", () => {
  const { store, api, browser } = owner();
  store.patch({ destination: initial.destination });
  expect(browser.travel(1, vi.fn())).toBe(false);
  expect(api.browserHistory).not.toHaveBeenCalled();
});
