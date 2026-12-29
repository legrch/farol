import type { BrowserWindow, WebContents } from "electron";
import { describe, expect, it, vi } from "vitest";
import { gatePopupPage, gateRoutePage } from "./gate";
import type { LiveRoute } from "../surface/live";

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

const guarded = {
  requiredAppName: "Farol DEV",
  requireAppForManualMessages: true,
};
const page = (answer: () => Promise<unknown>, url = HOME) => {
  const executeJavaScript = vi.fn(answer);
  const contents = { getURL: () => url, executeJavaScript };
  return { contents: contents as unknown as WebContents, executeJavaScript };
};

describe("the gate of the route's page", () => {
  it("touches no page the route does not protect", async () => {
    const { contents, executeJavaScript } = page(async () => true);
    await expect(gateRoutePage(liveRoute(), contents)).resolves.toBe(
      "installed",
    );
    expect(executeJavaScript).not.toHaveBeenCalled();
  });

  it.each([
    ["installed", async () => true],
    ["failed", async () => "yes"],
    ["failed", async () => Promise.reject(new Error("gone"))],
  ])("is %s only by the page's own true", async (result, answer) => {
    await expect(
      gateRoutePage(liveRoute({}, guarded), page(answer).contents),
    ).resolves.toBe(result);
  });

  it("decides nothing about a document that has moved on", async () => {
    let document = 1;
    const live = liveRoute({ documentGeneration: () => document }, guarded);
    const { contents } = page(async () => (document += 1) > 0);
    await expect(gateRoutePage(live, contents)).resolves.toBe("stale");
  });
});

describe("the gate of a popup", () => {
  const popup = (contents: WebContents) =>
    ({
      webContents: contents,
      isDestroyed: () => false,
    }) as unknown as BrowserWindow;

  it("never modifies an identity provider's page", async () => {
    const { contents, executeJavaScript } = page(
      async () => true,
      "https://accounts.google.com/signin",
    );
    const book = { has: () => true, generation: () => 0 };
    await expect(
      gatePopupPage(liveRoute({}, guarded), book, popup(contents)),
    ).resolves.toBe("installed");
    expect(executeJavaScript).not.toHaveBeenCalled();
  });

  it("is stale for a popup the route has let go", async () => {
    let held = true;
    const { contents } = page(async () => !(held = false));
    const book = { has: () => held, generation: () => 0 };
    await expect(
      gatePopupPage(liveRoute({}, guarded), book, popup(contents)),
    ).resolves.toBe("stale");
  });
});
