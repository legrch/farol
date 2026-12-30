// The page calls of a run, in order: a run must make exactly these. The page is
// scripted; nothing here is evidence about ChatGPT.
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({
  BrowserWindow: class {},
  session: { fromPartition: vi.fn() },
  systemPreferences: {
    askForMediaAccess: vi.fn(),
    getMediaAccessStatus: vi.fn(),
  },
}));

import { ChatGptRoute } from "../../apps/desktop/chatgpt/route";
import type { ChatGptTaskObserver } from "../../apps/desktop/chatgpt/turn/observer";

const HOME = "https://chatgpt.com/";
const CONVERSATION = "https://chatgpt.com/c/turn-0000-aaaa";

const prepared = {
  ready: true,
  baselineAssistantCount: 0,
  baselineUserCount: 0,
  baselineMessageIds: [],
};

type Page = Readonly<{
  url?: string;
  // What each Send script answers, in order.
  sends: readonly object[];
}>;

function kind(script: string): string {
  if (script.includes("return { composerVisible: composer, signInVisible:"))
    return "readiness";
  if (script.includes("stop.click()")) return "stop";
  if (script.includes("send.click()")) return "send";
  if (script.includes("bound: true")) return "bind";
  if (script.includes("const running = ["))
    return script.includes("navigated: true") ? "confirm" : "activity";
  if (script.includes("preparationStartedAt")) return "prepare";
  if (script.includes("farol.cancel.turn")) return "stamp";
  return `other:${script.slice(0, 60)}`;
}

function scripted(page: Page, trace: string[]) {
  const route = new ChatGptRoute({
    homeUrl: HOME,
    initialUrl: page.url ?? HOME,
    e2eOrigin: null,
    parent: () => null,
  });
  const sends = [...page.sends];
  vi.spyOn(route, "open").mockResolvedValue({ status: "opened" });
  Reflect.set(Reflect.get(route, "document"), "load", "loaded");
  Reflect.set(route, "routeWindow", {
    isDestroyed: () => false,
    webContents: {
      getURL: () => page.url ?? HOME,
      executeJavaScript: async (script: string) => {
        const call = kind(script);
        trace.push(call);
        switch (call) {
          case "readiness":
            return { composerVisible: true, signInVisible: false };
          case "activity":
            return { running: false };
          case "stamp":
            return true;
          case "prepare":
            return prepared;
          case "send":
            return sends.shift() ?? { activated: false };
          case "bind":
            return { bound: true, path: CONVERSATION };
          case "stop":
            return { activated: true };
          case "confirm":
            return { running: false };
          default:
            return {};
        }
      },
    },
  });
  return route;
}

// Every hook a run may be given, recorded between the page calls.
function hooks(trace: string[]): ChatGptTaskObserver {
  return {
    onDispatchIntent: () => {
      trace.push("intent");
    },
    beforeSend: () => {
      trace.push("gate");
      return true;
    },
  };
}

async function run(
  route: ChatGptRoute,
  observer: ChatGptTaskObserver,
  trace: string[],
) {
  const { state, code } = await route.runReadonlyTask("hello", [], observer);
  trace.push(`${state}:${code}`);
}

const sent = [{ activated: true }];
const retried = [{ activated: false }, { activated: true }];

describe("page calls of a run", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("sends once", async () => {
    const trace: string[] = [];
    const route = scripted({ sends: sent }, trace);
    await run(route, hooks(trace), trace);
    expect(trace).toEqual(TRACES.once);
  });

  it("asks the hooks again for each press", async () => {
    const trace: string[] = [];
    const route = scripted({ sends: retried }, trace);
    await run(route, hooks(trace), trace);
    expect(trace).toEqual(TRACES.retried);
  });

  it("runs a turn without hooks", async () => {
    const trace: string[] = [];
    const route = scripted({ sends: retried }, trace);
    await run(route, {}, trace);
    expect(trace).toEqual(TRACES.noHooks);
  });

  it("stops before the Send without touching the page", async () => {
    const trace: string[] = [];
    const route = scripted({ sends: sent }, trace);
    await run(
      route,
      {
        ...hooks(trace),
        onDispatchIntent: async () => {
          trace.push("intent");
          trace.push(`cancel:${await route.cancelActiveTask()}`);
        },
      },
      trace,
    );
    expect(trace).toEqual(TRACES.stoppedBeforeSend);
  });
});

const PLAIN = ["readiness", "activity", "prepare"];
const PRESS = ["intent", "gate", "send"];
const ANSWER = ["send_requested:null"];

const TRACES = {
  once: [...PLAIN, ...PRESS, ...ANSWER],
  retried: [...PLAIN, ...PRESS, ...PRESS, ...ANSWER],
  noHooks: [...PLAIN, "send", "send", "send_requested:null"],
  stoppedBeforeSend: [
    ...PLAIN,
    "intent",
    "cancel:cancelled",
    "failed_before_submit:CHATGPT_TASK_CANCELLED",
  ],
};
