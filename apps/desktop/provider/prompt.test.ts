import { describe, expect, it, vi } from "vitest";
import {
  MAX_PROMPT_CHARACTERS,
  promptFromInput,
  TypedMessages,
} from "./prompt";

const CHECKPOINT = "<checkpoint>";

function user(text: string): unknown {
  return {
    type: "message",
    role: "user",
    content: [{ type: "input_text", text }],
  };
}

function answer(text: string): unknown {
  return {
    type: "message",
    role: "assistant",
    content: [{ type: "output_text", text }],
  };
}

describe("provider prompt", () => {
  it("prefixes trusted context to a plain string input", () => {
    expect(promptFromInput("hello", null, CHECKPOINT)).toBe("hello");
    expect(promptFromInput("hello", "ctx", CHECKPOINT)).toBe("ctx\n\nhello");
  });

  it("refuses a prompt past the budget", () => {
    const over = "x".repeat(MAX_PROMPT_CHARACTERS + 1);
    expect(promptFromInput(over, null, CHECKPOINT)).toBeNull();
    expect(
      promptFromInput("x".repeat(MAX_PROMPT_CHARACTERS), null, CHECKPOINT),
    ).toHaveLength(MAX_PROMPT_CHARACTERS);
    expect(promptFromInput([user(over)], null, CHECKPOINT)).toBeNull();
  });

  it("keeps only the user messages after the last item the conversation produced", () => {
    const input = [
      user("old question"),
      answer("old answer"),
      user("first"),
      user("second"),
    ];
    expect(promptFromInput(input, null, CHECKPOINT)).toBe("first\n\nsecond");
    expect(promptFromInput(input, "ctx", CHECKPOINT)).toBe(
      "ctx\n\nfirst\n\nsecond",
    );
  });

  it("reads string content and drops messages carrying the checkpoint", () => {
    const input = [
      { type: "message", role: "user", content: "plain" },
      user(`before ${CHECKPOINT} after`),
      user("kept"),
    ];
    expect(promptFromInput(input, null, CHECKPOINT)).toBe("plain\n\nkept");
  });

  it("returns nothing when the turn has no user message", () => {
    expect(promptFromInput([], null, CHECKPOINT)).toBeNull();
    expect(promptFromInput([answer("a")], null, CHECKPOINT)).toBeNull();
    expect(promptFromInput([user(CHECKPOINT)], null, CHECKPOINT)).toBeNull();
    expect(promptFromInput([], "ctx", CHECKPOINT)).toBe("ctx");
  });

  it("says that an attachment of this turn was not delivered", () => {
    const message = {
      type: "message",
      role: "user",
      content: [
        { type: "input_text", text: "<image name=[Image #1]>" },
        { type: "input_image", image_url: "data:image/png;base64,YQ==" },
        { type: "input_text", text: "</image>" },
        { type: "input_text", text: "What is on it?" },
      ],
    };
    const prompt = promptFromInput([message], null, CHECKPOINT);
    expect(prompt).toContain("What is on it?");
    expect(prompt).toContain("was not delivered");
    expect(prompt).not.toContain("base64");
    expect(promptFromInput([user("plain")], null, CHECKPOINT)).toBe("plain");
  });

  // Codex keeps a refused message in the history, so it comes back in front of
  // every later one until the conversation answers.
  it("keeps every earlier message that fits around one that does not", () => {
    const prompt = promptFromInput(
      [user("rules"), user("x".repeat(MAX_PROMPT_CHARACTERS)), user("short")],
      null,
      CHECKPOINT,
    );
    expect(prompt).not.toContain("xxx");
    expect(prompt).toMatch(
      /^rules\n\n\[Farol: [^\]]*left out here\.\]\n\nshort$/u,
    );
  });

  it("leaves out an earlier message that no longer fits and says so", () => {
    const long = "x".repeat(MAX_PROMPT_CHARACTERS + 1);
    const prompt = promptFromInput(
      [user(long), user("short again")],
      null,
      CHECKPOINT,
    );
    expect(prompt).toContain("short again");
    expect(prompt).toContain("left out");
    expect(prompt).not.toContain("xxx");
    expect(
      promptFromInput([user("a"), user(long)], null, CHECKPOINT),
    ).toBeNull();
  });

  const sent = (id: string, text: string) => ({
    ...(user(text) as object),
    id,
  });

  it("types a message that comes again once, and says what it carries", () => {
    const carries: (readonly string[])[] = [];
    const typed = {
      held: new Set(["msg_1"]),
      carries: (ids: readonly string[]) => carries.push(ids),
    };
    expect(
      promptFromInput(
        [sent("msg_1", "first"), sent("msg_2", "second")],
        null,
        CHECKPOINT,
        typed,
      ),
    ).toBe("second");
    // Nothing else left: the newest is still sent.
    expect(
      promptFromInput([sent("msg_1", "first")], null, CHECKPOINT, typed),
    ).toBe("first");
    expect(carries).toEqual([["msg_2"], ["msg_1"]]);
  });

  it("does not say it carries a message it left out for its length", () => {
    const carries = vi.fn();
    promptFromInput(
      [
        sent("msg_1", "rules"),
        sent("msg_2", "x".repeat(MAX_PROMPT_CHARACTERS)),
        sent("msg_3", "short"),
      ],
      null,
      CHECKPOINT,
      { carries },
    );
    expect(carries).toHaveBeenCalledExactlyOnceWith(["msg_1", "msg_3"]);
  });

  it("holds messages for the one conversation that has them", () => {
    const typed = new TypedMessages();
    typed.confirm("thread", "c/a", ["msg_1"]);
    expect(typed.of("thread", "c/a").has("msg_1")).toBe(true);
    expect(typed.of("thread", "c/b").size).toBe(0);
    expect(typed.of("thread", null).size).toBe(0);
    typed.confirm("thread", "c/b", ["msg_2"]);
    expect(typed.of("thread", "c/a").size).toBe(0);
  });

  it("remembers a bounded number of messages and threads", () => {
    const typed = new TypedMessages();
    for (let n = 0; n <= 64; n += 1) {
      typed.confirm("thread", "c/a", [`msg_${n}`]);
    }
    expect(typed.of("thread", "c/a").has("msg_0")).toBe(false);
    expect(typed.of("thread", "c/a").has("msg_64")).toBe(true);
    for (let n = 0; n < 256; n += 1) {
      typed.confirm(`other-${n}`, "c/a", ["msg"]);
    }
    expect(typed.of("thread", "c/a").size).toBe(0);
    expect(typed.of("other-255", "c/a").size).toBe(1);
  });
});
