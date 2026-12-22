// Where the page asks for permission to Send, relative to the click, when the
// first click found nothing to press. The page is scripted; nothing here is
// evidence about ChatGPT.
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({
  BrowserWindow: class {},
  session: { fromPartition: vi.fn() },
  systemPreferences: {
    askForMediaAccess: vi.fn(),
    getMediaAccessStatus: vi.fn(),
  },
}));

import {
  ChatGptRoute,
  type ChatGptTaskObserver,
} from "../../src/apps/desktop/chatgpt/route";

// The page finds nothing to click once, then clicks, then shows the answer.
function scriptedRoute(log: string[]) {
  const clicks = [{ activated: false }, { activated: true }];
  const answered = {
    assistantCount: 1,
    assistantCharacters: 4,
    assistantText: "Done",
    userCount: 1,
    turnUserId: "user-current",
    turnAssistantId: "assistant-current",
    busy: false,
    sendVisible: true,
    signInVisible: false,
    errorVisible: false,
  };
  const route = new ChatGptRoute({
    homeUrl: "https://chatgpt.com/",
    initialUrl: "https://chatgpt.com/",
    e2eOrigin: null,
    parent: () => null,
    taskPollMs: 1,
  });
  let prepared = false;
  vi.spyOn(route, "open").mockResolvedValue({ status: "opened" });
  Reflect.set(route, "load", "loaded");
  Reflect.set(route, "routeWindow", {
    isDestroyed: () => false,
    webContents: {
      getURL: () => "https://chatgpt.com/",
      executeJavaScript: async (script: string) => {
        if (
          script.includes("return { composerVisible: composer, signInVisible:")
        )
          return { composerVisible: true, signInVisible: false };
        if (script.includes("const running = [")) return { running: false };
        // A Route B turn leaves its epoch in the page.
        if (script.includes("farol.cancel.turn")) return true;
        if (script.includes("send.click()")) {
          log.push("click");
          return clicks.shift() ?? { activated: false };
        }
        if (!prepared) {
          prepared = true;
          return {
            ready: true,
            baselineAssistantCount: 0,
            baselineUserCount: 0,
            baselineMessageIds: [],
          };
        }
        return answered;
      },
    },
  });
  return route;
}

describe("Send grant around a click that found nothing to press", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  const gates = (
    log: string[],
    intent: () => void = () => undefined,
  ): ChatGptTaskObserver => ({
    onDispatchIntent: () => {
      log.push("intent");
      intent();
    },
    beforeSend: () => {
      log.push("beforeSend");
      return true;
    },
  });

  it("asks again before the second click, each time ahead of the script", async () => {
    const log: string[] = [];
    await expect(
      scriptedRoute(log).runReadonlyTask("hello", [], gates(log)),
    ).resolves.toMatchObject({ state: "completed", outputText: "Done" });
    expect(log).toEqual([
      "intent",
      "beforeSend",
      "click",
      "intent",
      "beforeSend",
      "click",
    ]);
  });

  it("retries a Route B turn, which passes no gate", async () => {
    const log: string[] = [];
    const route = scriptedRoute(log);
    route.admitRouteBTurn();
    await expect(
      route.runReadonlyTask("hello", [], {
        onTextDelta: () => undefined,
        onVisibleItem: () => undefined,
      }),
    ).resolves.toMatchObject({ state: "completed", outputText: "Done" });
    expect(log).toEqual(["click", "click"]);
  });

  it.each([
    [1, []],
    [2, ["intent", "beforeSend", "click"]],
  ])(
    "reports nothing sent when the intent write of attempt %i fails",
    async (failing, before) => {
      const log: string[] = [];
      let attempts = 0;
      const observer = gates(log, () => {
        attempts += 1;
        if (attempts === failing) throw new Error("INTENT_REFUSED");
      });
      await expect(
        scriptedRoute(log).runReadonlyTask("hello", [], observer),
      ).resolves.toMatchObject({ state: "failed_before_submit" });
      expect(log).toEqual([...before, "intent"]);
    },
  );
});
