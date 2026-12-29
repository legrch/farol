import { expect, it } from "vitest";
import type { Turn } from "./begin";
import { monotonicNow } from "../clock";
import { followTurn } from "./follow";
import type { PreparedTurn } from "./prepare";
import { TurnSeen } from "./result";

const HOME = "https://chatgpt.com/";

// The n-th probe (from 0) finds this address and this answer.
function following(polls: readonly (readonly [string, string])[]) {
  let poll = 0;
  const at = () => polls[Math.min(poll, polls.length - 1)]!;
  const page = {
    isDestroyed: () => false,
    webContents: { getURL: () => at()[0] },
  };
  const deltas: string[] = [];
  const turn = {
    call: {
      prompt: "hello",
      observer: {
        onTextDelta: ({ delta }: { delta: string }) => deltas.push(delta),
      },
    },
    route: {
      options: { e2eOrigin: null },
      surface: () => page,
      pollDelay: async () => void (poll += 1),
    },
    seen: new TurnSeen(),
    deadline: monotonicNow() + 1_000,
    superseded: () => false,
    throwIfCancelled: () => {},
    execute: async () => ({
      assistantCount: 1,
      assistantCharacters: at()[1].length,
      assistantText: at()[1],
      userCount: 1,
      turnUserId: "u",
      turnAssistantId: "a",
      busy: false,
      sendVisible: true,
      signInVisible: false,
      errorVisible: false,
    }),
  } as unknown as Turn;
  const prepared = {
    target: { candidate: page, url: HOME },
    task: { baselineMessageIds: [] },
  } as unknown as PreparedTurn;
  return { result: followTurn(turn, prepared), deltas };
}

it("follows the answer into the one conversation the Send created", async () => {
  const h = following([
    [HOME, "Do"],
    [`${HOME}c/mine-0001`, "Done"],
  ]);
  await expect(h.result).resolves.toMatchObject({
    state: "completed",
    outputText: "Done",
    conversationUrl: `${HOME}c/mine-0001`,
  });
  expect(h.deltas).toEqual(["Do", "ne"]);
});

it("does not follow the page into another conversation", async () => {
  const h = following([
    [`${HOME}c/mine-0001`, "Do"],
    [`${HOME}c/other-0001`, "Done"],
  ]);
  await expect(h.result).resolves.toMatchObject({
    state: "outcome_unknown",
    code: "CHATGPT_TASK_PAGE_LOST",
    outputText: "Do",
  });
});

it("cannot tell once the text it had read is another one", async () => {
  const h = following([
    [HOME, "Do"],
    [HOME, "Other"],
  ]);
  await expect(h.result).resolves.toMatchObject({
    state: "outcome_unknown",
    code: "CHATGPT_TASK_OUTPUT_CHANGED",
  });
});
