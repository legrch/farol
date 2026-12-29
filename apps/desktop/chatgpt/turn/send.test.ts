import { expect, it, vi } from "vitest";
import type { Turn } from "./begin";
import type { PreparedTurn } from "./prepare";
import { TurnSeen } from "./result";
import { sendTurn } from "./send";

function sending(answer: unknown, observer: object = {}) {
  const active = { epoch: 1, dispatched: false };
  const seen = new TurnSeen();
  const atHandOver: unknown[] = [];
  const execute = vi.fn(async () => {
    atHandOver.push([active.dispatched, seen.phase]);
    return answer;
  });
  const turn = {
    call: { observer, profile: "ordinary" },
    route: { heldSends: () => [] },
    seen,
    active,
    timing: () => {},
    throwIfCancelled: () => {},
    execute,
  } as unknown as Turn;
  const prepared = {
    target: { candidate: {}, href: () => "", refusal: () => null },
    task: {},
  } as unknown as PreparedTurn;
  return {
    send: () => sendTurn(turn, prepared),
    active,
    seen,
    execute,
    atHandOver,
  };
}

it("marks the turn as sent before the script leaves", async () => {
  const h = sending({ activated: true });
  await expect(h.send()).resolves.toBe("submitted");
  expect(h.atHandOver).toEqual([[true, "awaiting_acknowledgement"]]);
  expect(h.seen.phase).toBe("submitted");
});

it("sends nothing the owner's gate holds back", async () => {
  const h = sending({ activated: true }, { beforeSend: () => false });
  await expect(h.send()).resolves.toMatchObject({
    state: "failed_before_submit",
    code: "CHATGPT_SUBMIT_UNAVAILABLE",
  });
  expect(h.execute).not.toHaveBeenCalled();
  expect(h.active.dispatched).toBe(false);
});

it("cannot tell after an answer it does not know, and does not try again", async () => {
  const h = sending("nonsense");
  await expect(h.send()).resolves.toMatchObject({
    state: "outcome_unknown",
    code: "CHATGPT_TASK_ERROR",
  });
  expect(h.execute).toHaveBeenCalledOnce();
});
