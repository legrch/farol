// The page calls of a run that has no Send grant port, in order. The traces were
// recorded on the code before the port existed: a run without one must still
// make exactly these calls. The page is scripted; nothing here is evidence about
// ChatGPT.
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

const HOME = "https://chatgpt.com/";
const CONVERSATION = "https://chatgpt.com/c/turn-0000-aaaa";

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
const working = { ...answered, busy: true, sendVisible: false };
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
  probe?: () => object;
  onSend?: (route: ChatGptRoute) => unknown;
  onProbe?: (route: ChatGptRoute) => void;
}>;

function kind(script: string): string {
  if (script.includes("return { composerVisible: composer, signInVisible:"))
    return "readiness";
  if (script.includes("stop.click()")) return "stop";
  if (script.includes("send.click()")) return "send";
  if (script.includes("bound: true")) return "bind";
  if (script.includes("const running = ["))
    return script.includes("navigated: true") ? "confirm" : "activity";
  if (script.includes("CHATGPT_PUBLIC_USER_AMBIGUOUS")) return "probe";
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
    taskPollMs: 1,
  });
  const sends = [...page.sends];
  vi.spyOn(route, "open").mockResolvedValue({ status: "opened" });
  Reflect.set(route, "load", "loaded");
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
            await page.onSend?.(route);
            return sends.shift() ?? { activated: false };
          case "probe":
            page.onProbe?.(route);
            return page.probe?.() ?? answered;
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
    onSendAcknowledged: () => {
      trace.push("acknowledged");
    },
    onTextDelta: ({ text }) => {
      trace.push(`delta:${text}`);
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

describe("page calls of a run without a Send grant port", () => {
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

  it("runs an admitted Route B turn without hooks", async () => {
    const trace: string[] = [];
    const route = scripted({ sends: retried }, trace);
    route.admitRouteBTurn();
    await run(route, {}, trace);
    expect(trace).toEqual(TRACES.routeB);
  });

  it("stops before the Send without touching the page", async () => {
    const trace: string[] = [];
    const route = scripted({ sends: sent }, trace);
    route.admitRouteBTurn();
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

  it("stops a sent turn through the page", async () => {
    const trace: string[] = [];
    let cancel: Promise<unknown> | null = null;
    let probes = 0;
    const route = scripted(
      {
        url: CONVERSATION,
        sends: sent,
        probe: () => working,
        onProbe: (current) => {
          if ((probes += 1) !== 2) return;
          cancel = current
            .cancelActiveTask()
            .then((outcome) => trace.push(`cancel:${outcome}`));
        },
      },
      trace,
    );
    route.admitRouteBTurn();
    await run(route, {}, trace);
    await cancel;
    // The run and the Stop's confirmation overlap: only each one's order is
    // fixed.
    const stop = ["bind", "stop", "confirm", "cancel:cancelled"];
    expect(trace.filter((call) => stop.includes(call))).toEqual(stop);
    expect(
      trace.filter((call) => call !== "probe" && !stop.includes(call)),
    ).toEqual(TRACES.stoppedAfterSend);
  });
});

// Every Route B turn marks its page twice before it prepares the page.
const MARKED = ["readiness", "stamp", "stamp", "activity", "prepare"];
const PLAIN = ["readiness", "activity", "prepare"];
const PRESS = ["intent", "gate", "send"];
const ANSWER = [
  "acknowledged",
  "probe",
  "delta:Done",
  "probe",
  "probe",
  "probe",
  "completed:null",
];

const TRACES = {
  once: [...PLAIN, ...PRESS, ...ANSWER],
  retried: [...PLAIN, ...PRESS, ...PRESS, ...ANSWER],
  routeB: [
    ...MARKED,
    "send",
    "send",
    "probe",
    "probe",
    "probe",
    "probe",
    "completed:null",
  ],
  stoppedBeforeSend: [
    ...MARKED,
    "intent",
    "cancel:cancelled",
    "failed_before_submit:CHATGPT_TASK_CANCELLED",
  ],
  stoppedAfterSend: [...MARKED, "send", "outcome_unknown:CHATGPT_TASK_ERROR"],
};
