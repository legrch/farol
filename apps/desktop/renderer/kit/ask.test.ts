import { describe, expect, it, vi } from "vitest";
import { z } from "zod";
import { ask } from "./ask";

const context = { profileId: "profile", backendGeneration: "current" };
const other = { ...context, backendGeneration: "earlier" };
const replies = z.object({
  context: z.object({ profileId: z.string(), backendGeneration: z.string() }),
  value: z.string(),
});
const refusals = {
  unavailable: "UNAVAILABLE",
  stale: "STALE",
  crossed: "CROSSED",
};

function fixture(reply: unknown, superseded = false) {
  const open = vi.fn(() => ({ context, superseded: () => superseded }));
  const send = vi.fn(async () => reply);
  const run = () => ask({ open }, send, "question", replies, refusals);
  return { run, send };
}

describe("one question of the session", () => {
  it("is sent once in the context of the read", async () => {
    const f = fixture({ context, value: "answer" });
    expect(await f.run()).toEqual({ context, value: "answer" });
    expect(f.send.mock.calls).toEqual([[{ context, query: "question" }]]);
  });

  it("is not sent where no read is available", async () => {
    const send = vi.fn();
    await expect(
      ask({ open: () => null }, send, "question", replies, refusals),
    ).rejects.toThrow("UNAVAILABLE");
    expect(send).not.toHaveBeenCalled();
  });

  it("drops an answer the session has moved past before reading it", async () => {
    await expect(fixture({ malformed: true }, true).run()).rejects.toThrow(
      "STALE",
    );
  });

  it("refuses an answer of another shape or another context", async () => {
    await expect(fixture({ context }).run()).rejects.toThrow(z.ZodError);
    await expect(
      fixture({ context: other, value: "answer" }).run(),
    ).rejects.toThrow("CROSSED");
  });

  it("passes on what the bridge failed with, and asks no more", async () => {
    const f = fixture(null);
    f.send.mockRejectedValueOnce(new Error("bridge"));
    await expect(f.run()).rejects.toThrow("bridge");
    expect(f.send).toHaveBeenCalledTimes(1);
  });
});
