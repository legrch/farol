import { describe, expect, it, vi } from "vitest";
import { ZodError } from "zod";
import { read } from "./read";

const context = { profileId: "profile", backendGeneration: "current" };
const key = { backendGeneration: "original", operationId: "operation" };
const entry = {
  key,
  turnId: "turn",
  turnGeneration: "1",
  resultId: "result",
  conversationId: "conversation",
};
const value = { kind: "result", entry, text: "saved" };
const answer = { context, value };

function fixture(reply: unknown = answer, superseded = false) {
  const open = vi.fn(() => ({ context, superseded: () => superseded }));
  const send = vi.fn(async () => structuredClone(reply));
  return { session: { open }, open, send };
}

describe("read of a saved answer", () => {
  it("asks once for the chosen key and freezes the answer", async () => {
    const f = fixture();
    const copy = await read(f.session, f.send, 0, key);
    expect(f.send.mock.calls).toEqual([
      [{ context, query: { kind: "result", offset: 0, key } }],
    ]);
    expect(copy).toEqual(answer);
    expect(Object.isFrozen(copy.value.entry.key)).toBe(true);
  });

  it("parses the request before it asks whether a read is available", async () => {
    const f = fixture();
    await expect(
      read(f.session, f.send, 0, { ...key, operationId: "" }),
    ).rejects.toThrow(ZodError);
    expect(f.open).not.toHaveBeenCalled();
  });

  it("sends nothing while a read is not available", async () => {
    const send = vi.fn();
    await expect(read({ open: () => null }, send, 0, key)).rejects.toThrow(
      "CHAT_HISTORY_UNAVAILABLE",
    );
    expect(send).not.toHaveBeenCalled();
  });

  it("calls a superseded answer stale before it parses it", async () => {
    const f = fixture("not an answer", true);
    await expect(read(f.session, f.send, 0, key)).rejects.toThrow(
      "CHAT_HISTORY_STALE",
    );
  });

  it("judges the answer by the key it asked with", async () => {
    const f = fixture();
    const chosen = { ...key };
    const asked = read(f.session, f.send, 0, chosen);
    chosen.operationId = "other";
    expect((await asked).value.entry.key).toEqual(key);
    const crossed = fixture(withKey({ ...key, operationId: "other" }));
    const own = { ...key };
    const refused = read(crossed.session, crossed.send, 0, own);
    own.operationId = "other";
    await expect(refused).rejects.toThrow("CHAT_HISTORY_CROSSED");
  });

  it.each([
    [
      "another context",
      { context: { ...context, backendGeneration: "successor" }, value },
    ],
    [
      "another kind",
      { context, value: { kind: "page", offset: 0, total: 0, entries: [] } },
    ],
    ["another operation", withKey({ ...key, operationId: "other" })],
    ["another generation", withKey({ ...key, backendGeneration: "older" })],
  ])("refuses %s as crossed", async (_name, reply) => {
    const f = fixture(reply);
    await expect(read(f.session, f.send, 0, key)).rejects.toThrow(
      "CHAT_HISTORY_CROSSED",
    );
  });
});

function withKey(other: typeof key) {
  return { context, value: { ...value, entry: { ...entry, key: other } } };
}
