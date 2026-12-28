// Replays the rows of tests/fixtures/chatgpt-send-cases.json against the page
// route: what is asked before each Send, how many Sends leave and what the
// run reports. The page is scripted; nothing here is evidence about ChatGPT.
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({
  BrowserWindow: class {},
  session: { fromPartition: vi.fn() },
  systemPreferences: {
    askForMediaAccess: vi.fn(),
    getMediaAccessStatus: vi.fn(),
  },
}));

import { ChatGptRoute } from "../../src/apps/desktop/chatgpt/route";
import type { ChatGptTaskObserver } from "../../src/apps/desktop/chatgpt/observer";
import table from "../fixtures/chatgpt-send-cases.json" with { type: "json" };

type Attempt = Readonly<{
  intent?: "written" | "fails";
  gate?: "allows" | "denies" | "fails";
  activation:
    "sent" | "nothingToPress" | "refused" | "answerLost" | "answerUnreadable";
}>;

type Row = Readonly<{
  name: string;
  hooks: "intentAndGate" | "none";
  attempts: readonly Attempt[];
  expect: Readonly<{
    trace: readonly string[];
    dispatches: number;
    mayHaveSent: boolean;
    result: Readonly<{ state: string; code: string | null }>;
  }>;
}>;

// The page answers each Send script with the next attempt, and after a sent
// one shows a finished answer.
function scriptedRoute(dispatch: () => Attempt["activation"]) {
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
  Reflect.set(Reflect.get(route, "document"), "load", "loaded");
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
        // An admitted turn leaves its epoch in the page.
        if (script.includes("farol.cancel.turn")) return true;
        if (script.includes("send.click()")) {
          switch (dispatch()) {
            case "sent":
              return { activated: true };
            case "nothingToPress":
              return { activated: false };
            case "refused":
              return { navigated: true };
            case "answerLost":
              throw new Error("ANSWER_LOST");
            case "answerUnreadable":
              return {};
          }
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

describe("Send grant", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it.each(table.rows as unknown as readonly Row[])(
    "$name",
    async ({ hooks, attempts, expect: expected }) => {
      const trace: string[] = [];
      const asked = { intent: 0, gate: 0, dispatch: 0 };
      // The k-th time the run asks, it gets the k-th attempt's answer.
      const next = (word: keyof typeof asked) => {
        trace.push(word);
        return attempts[asked[word]++];
      };
      const route = scriptedRoute(
        () => next("dispatch")?.activation ?? "nothingToPress",
      );
      let observer: ChatGptTaskObserver;
      if (hooks === "none") {
        observer = {
          onTextDelta: () => undefined,
          onVisibleItem: () => undefined,
        };
      } else {
        observer = {
          onDispatchIntent: () => {
            if (next("intent")?.intent === "fails") {
              throw new Error("INTENT_NOT_WRITTEN");
            }
          },
          beforeSend: () => {
            const gate = next("gate")?.gate;
            if (gate === "fails") throw new Error("GATE_FAILED");
            return gate !== "denies";
          },
        };
      }

      const result = await route.runReadonlyTask("hello", [], observer);

      expect({
        trace,
        dispatches: asked.dispatch,
        mayHaveSent: result.state !== "failed_before_submit",
        result: { state: result.state, code: result.code },
      }).toEqual(expected);
    },
  );
});
