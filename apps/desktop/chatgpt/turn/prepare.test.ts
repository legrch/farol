import { expect, it, vi } from "vitest";
import type { Turn } from "./begin";
import { monotonicNow } from "../clock";
import { prepareTurn } from "./prepare";
import { TurnSeen } from "./result";

const URL = "https://chatgpt.com/";
const composed = {
  ready: true,
  preparedComposerText: "hello",
  baselineAssistantCount: 0,
  baselineUserCount: 0,
  baselineMessageIds: [],
};

// Answers the scripts of a turn without a required app: activity, then compose.
function preparing(
  answers: readonly unknown[],
  over: {
    status?: string;
    state?: string;
    url?: string;
    states?: string[];
  } = {},
) {
  let document = 1;
  const url = over.url ?? URL;
  const states = [...(over.states ?? [])];
  const candidate = {
    isDestroyed: () => false,
    webContents: { getURL: () => url },
  };
  const observation = { state: over.state ?? "authenticated" };
  const execute = vi.fn();
  for (const answer of answers) execute.mockResolvedValueOnce(answer);
  const turn = {
    call: {
      prompt: "hello",
      attachments: [],
      observer: { ping: over.states !== undefined || over.url !== undefined },
      profile: "ordinary",
    },
    route: {
      options: { homeUrl: URL },
      pollDelay: async () => {},
      open: async () => ({ status: over.status ?? "opened" }),
      surface: () => candidate,
      markTurn: () => {},
      recordActivity: () => {},
      documentGeneration: () => document,
      readiness: {
        sequence: () => 1,
        latest: () => ({
          surface: candidate,
          documentGeneration: 1,
          url,
          observation,
          sequence: 1,
        }),
      },
    },
    seen: new TurnSeen(),
    active: { epoch: 1, dispatched: false },
    deadline: monotonicNow() + 1_000,
    timing: () => {},
    superseded: () => false,
    throwIfCancelled: () => {},
    observeReadiness: async () => {
      const state = states.shift();
      return state ? { state } : observation;
    },
    execute,
  } as unknown as Turn;
  return { turn, execute, replaceDocument: () => (document += 1) };
}

it("leaves the composer filled and the page bound", async () => {
  const h = preparing([{ running: false }, composed]);
  const prepared = await prepareTurn(h.turn);
  if ("refused" in prepared) throw new Error("refused");
  expect(prepared.task.preparedComposerText).toBe("hello");
  expect(prepared.target.refusal()).toBeNull();
  h.replaceDocument();
  expect(prepared.target.refusal()?.code).toBe(
    "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT",
  );
});

it.each([
  ["CHATGPT_PAGE_UNREACHABLE", [], { status: "unreachable" }, 0],
  ["CHATGPT_SIGN_IN_REQUIRED", [], { state: "signed_out" }, 0],
  ["CHATGPT_TASK_IN_PROGRESS", [{ running: true }], {}, 1],
  ["CHATGPT_UI_UNRECOGNIZED", [null], {}, 1],
  ["CHATGPT_COMPOSER_UNAVAILABLE", [{ running: false }, null], {}, 2],
])(
  "refuses with %s and goes no further",
  async (code, answers, over, scripts) => {
    const h = preparing(answers, over);
    await expect(prepareTurn(h.turn)).resolves.toMatchObject({
      refused: { code },
    });
    expect(h.execute).toHaveBeenCalledTimes(scripts);
  },
);

it("lets a Ping wait for a chat that has not drawn its composer", async () => {
  const h = preparing([{ running: false }, composed], {
    states: ["signed_out", "unknown"],
  });
  expect(await prepareTurn(h.turn)).toHaveProperty("task");
});

it.each([
  "https://chatgpt.com/c/old",
  "https://chatgpt.com/?temporary-chat=true",
])("sends no Ping into %s", async (url) => {
  const h = preparing([], { url });
  await expect(prepareTurn(h.turn)).resolves.toMatchObject({
    refused: { code: "CHATGPT_PAGE_UNREACHABLE" },
  });
  expect(h.execute).not.toHaveBeenCalled();
});
