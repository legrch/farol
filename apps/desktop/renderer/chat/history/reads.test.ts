import { expect, it, vi } from "vitest";
import { reads } from "./reads";

const context = { profileId: "profile", backendGeneration: "current" };
const key = { backendGeneration: "original", operationId: "operation" };
const entry = {
  key,
  turnId: "turn",
  turnGeneration: "1",
  resultId: "result",
  conversationId: "conversation",
};

it("asks each operation of the session and the bridge it was given", async () => {
  const session = { open: () => ({ context, superseded: () => false }) };
  const send = vi.fn(async ({ query }: { query: { kind: string } }) => ({
    context,
    value:
      query.kind === "list"
        ? { kind: "page", offset: 0, total: 1, entries: [entry] }
        : { kind: "result", entry, text: "answer" },
  }));
  const history = reads(session, send);
  expect((await history.list(0)).value.entries).toEqual([entry]);
  expect((await history.read(0, key)).value.text).toBe("answer");
  expect(send.mock.calls.map(([request]) => request.query)).toEqual([
    { kind: "list", offset: 0 },
    { kind: "result", offset: 0, key },
  ]);
});
