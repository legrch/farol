import { describe, expect, it } from "vitest";
import { turn, turnFixture } from "../../../../../tests/renderer/turn-fixture";
import { act } from "./act";

const command = () => ({ kind: "chatgpt.inspect-chat-account" }) as never;

describe("one command about the current turn", () => {
  it("is sent once, after the view was told of it", async () => {
    const f = turnFixture();
    expect(await act(f.facade, "observe", command, f.sending)).toMatchObject({
      kind: "answered",
    });
    expect(f.log).toEqual(["sending", "sent"]);
    expect(f.configure).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["a stale window", { status: "stale" }],
    ["another build", { buildId: "other" }],
    ["no conversation", { readConversation: null }],
    [
      "a pending intention",
      { intents: { other: { id: "other", state: "pending" } } },
    ],
  ])("is not sent with %s", async (_name, over) => {
    const f = turnFixture(turn, over);
    expect(await act(f.facade, "observe", command, f.sending)).toEqual({
      kind: "skipped",
    });
    expect(f.log).toEqual([]);
  });

  it("reports a lost reply without sending again", async () => {
    const f = turnFixture();
    f.configure.mockRejectedValueOnce(new Error("lost"));
    expect(await act(f.facade, "observe", command, f.sending)).toEqual({
      kind: "lost",
    });
    expect(f.configure).toHaveBeenCalledTimes(1);
  });
});
