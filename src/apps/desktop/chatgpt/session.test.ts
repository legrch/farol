import { EventEmitter } from "node:events";
import type { Session, WebContents } from "electron";
import { expect, it, vi } from "vitest";

vi.mock("electron", () => ({
  systemPreferences: {
    askForMediaAccess: vi.fn(),
    getMediaAccessStatus: vi.fn(),
  },
}));

import type { LiveRoute } from "./live";
import { hardenPage, hardenSession } from "./session";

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

it("hardens a session once, whichever route comes first", () => {
  const setPermissionRequestHandler = vi.fn();
  // Whatever else is set on the session is of no interest here.
  const shared = new Proxy(
    { setPermissionRequestHandler },
    { get: (own, key) => Reflect.get(own, key) ?? vi.fn() },
  ) as unknown as Session;
  hardenSession(shared);
  hardenSession(shared);
  expect(setPermissionRequestHandler).toHaveBeenCalledOnce();
});

it("follows the route's own page and not a popup's", () => {
  const contents = () =>
    Object.assign(new EventEmitter(), {
      setWindowOpenHandler: vi.fn(),
      getURL: () => HOME,
    });
  const track = vi.fn((allowed: (url: string) => boolean) => [
    allowed(HOME),
    allowed("https://example.com/"),
  ]);
  const ports = {
    title: () => "ChatGPT",
    signIn: { blocked: () => {} },
    adoptPopup: () => {},
  };
  const popup = contents();
  hardenPage(liveRoute(), popup as unknown as WebContents, {
    ...ports,
    track: null,
  });
  expect(popup.setWindowOpenHandler).toHaveBeenCalledOnce();
  expect(track).not.toHaveBeenCalled();
  hardenPage(liveRoute(), contents() as unknown as WebContents, {
    ...ports,
    track,
  });
  expect(track).toHaveReturnedWith([true, false]);
});
