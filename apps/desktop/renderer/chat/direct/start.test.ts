import { expect, it } from "vitest";
import { directFixture } from "../../../../../tests/renderer/direct-fixture";
import { conversationDraftKey } from "../conversation/draft";
import { start } from "./start";

const view = { operationId: "operation", binding: {} } as never;
const next = conversationDraftKey(view)!;
const typed = {
  readConversation: {
    origin: "typed",
    operationId: "operation",
    turns: [{ view }],
  },
};
function fixture(over: object = {}) {
  const f = directFixture(over);
  f.drafts.capture("key", "First", 0, 0);
  return f;
}

it("sends the typed message under the checked account", async () => {
  const f = fixture();
  await start(f.facade, "key", () => false, f.sending);
  expect(f.log).toEqual(["sending", "sent"]);
  expect(f.configure.mock.calls).toEqual([
    [
      {
        kind: "chatgpt.start-conversation",
        operationId: "operation",
        confirmationId: "confirmation",
        prompt: "First",
      },
      "chat-direct:start:operation",
    ],
  ]);
  expect(f.drafts.read("key").text).toBe("");
});

it.each([false, true])(
  "moves a newer draft to the conversation (composing=%s)",
  async (composing) => {
    const f = fixture();
    f.configure.mockImplementationOnce(async () => {
      f.drafts.capture("key", "Newer", 0, 0);
      f.become(typed);
      return { id: "i", state: "applied", code: null };
    });
    await start(f.facade, "key", () => composing, f.sending);
    expect(f.drafts.read(next).text).toBe("Newer");
  },
);

it("keeps the draft of a send that was not applied", async () => {
  const f = fixture();
  f.configure.mockRejectedValueOnce(new Error("lost"));
  expect(await start(f.facade, "key", () => false, f.sending)).toEqual({
    kind: "lost",
  });
  expect(f.drafts.read("key").text).toBe("First");
});

it.each([
  ["no account is checked", { directChatPreview: null }, "First"],
  [
    "the message was already sent",
    {
      intents: {
        checked: { id: "checked", state: "applied" },
        "chat-direct:start:operation": { id: "s", state: "refused" },
      },
    },
    "First",
  ],
  ["the message is blank", {}, " "],
])("sends nothing where %s", async (_name, over, text) => {
  const f = fixture(over);
  f.drafts.capture("key", text, 0, 0);
  expect(await start(f.facade, "key", () => false, f.sending)).toEqual({
    kind: "skipped",
  });
  expect(f.log).toEqual([]);
});
