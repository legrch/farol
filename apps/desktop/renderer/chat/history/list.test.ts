import { describe, expect, it, vi } from "vitest";
import { ZodError } from "zod";
import { list } from "./list";

const context = { profileId: "profile", backendGeneration: "current" };
const key = { backendGeneration: "original", operationId: "operation" };
const entry = {
  key,
  turnId: "turn",
  turnGeneration: "1",
  resultId: "result",
  conversationId: "conversation",
};
const value = { kind: "page", offset: 0, total: 1, entries: [entry] };
const answer = { context, value };

function fixture(reply: unknown = answer, superseded = false) {
  const open = vi.fn(() => ({ context, superseded: () => superseded }));
  const send = vi.fn(async () => structuredClone(reply));
  return { session: { open }, open, send };
}

describe("list of saved answers", () => {
  it("asks once in the context of the read and freezes the answer", async () => {
    const f = fixture();
    const page = await list(f.session, f.send, 0);
    expect(f.send.mock.calls).toEqual([
      [{ context, query: { kind: "list", offset: 0 } }],
    ]);
    expect(page).toEqual(answer);
    expect(Object.isFrozen(page.value.entries[0])).toBe(true);
  });

  it("parses the request before it asks whether a read is available", async () => {
    const f = fixture();
    await expect(list(f.session, f.send, -1)).rejects.toThrow(ZodError);
    expect(f.open).not.toHaveBeenCalled();
  });

  it("sends nothing while a read is not available", async () => {
    const send = vi.fn();
    await expect(list({ open: () => null }, send, 0)).rejects.toThrow(
      "CHAT_HISTORY_UNAVAILABLE",
    );
    expect(send).not.toHaveBeenCalled();
  });

  it("calls a superseded answer stale before it parses it", async () => {
    const f = fixture("not an answer", true);
    await expect(list(f.session, f.send, 0)).rejects.toThrow(
      "CHAT_HISTORY_STALE",
    );
  });

  it("refuses a malformed answer", async () => {
    const f = fixture({ context, value: { ...value, total: 2 } });
    await expect(list(f.session, f.send, 0)).rejects.toThrow(ZodError);
  });

  it.each([
    [
      "another context",
      { context: { ...context, backendGeneration: "successor" }, value },
    ],
    [
      "another offset",
      { context, value: { ...value, offset: 1, entries: [] } },
    ],
    ["another kind", { context, value: { kind: "result", entry, text: "" } }],
  ])("refuses %s as crossed", async (_name, reply) => {
    const f = fixture(reply);
    await expect(list(f.session, f.send, 0)).rejects.toThrow(
      "CHAT_HISTORY_CROSSED",
    );
  });
});
