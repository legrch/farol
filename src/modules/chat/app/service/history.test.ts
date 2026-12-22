import { describe, expect, it } from "vitest";
import { historyCursor, readCodexTaskHistory } from "./history";

const request = {
  threadId: "thread",
  turnId: "turn",
  workspaceId: "workspace",
  projectId: "project",
};
const thread = { id: "thread", projectId: "project", cwd: "/work" };
const turns = { data: [{ id: "turn", status: "completed" }] };
const items = {
  data: [
    {
      turnId: "turn",
      item: {
        id: "user",
        type: "userMessage",
        content: [{ type: "text", text: "hi" }, { type: "image" }],
      },
    },
    {
      turnId: "turn",
      item: { id: "agent", type: "agentMessage", text: "done" },
    },
    { turnId: "turn", item: { id: "tool", type: "commandExecution" } },
  ],
};

function read(
  replies: Partial<Record<"thread" | "turns" | "items", unknown>> = {},
  admitted: () => boolean = () => true,
) {
  const all = { thread: { thread }, turns, items, ...replies };
  const methods: string[] = [];
  const result = readCodexTaskHistory(
    {
      request: async (method) => {
        methods.push(method);
        return method === "thread/read"
          ? all.thread
          : method === "thread/turns/list"
            ? all.turns
            : all.items;
      },
    },
    request,
    "/work",
    1,
    admitted,
  );
  return { result, methods };
}

describe("stored task history", () => {
  it("reads one turn's text and marks everything else omitted", async () => {
    const { result, methods } = read();
    await expect(result).resolves.toMatchObject({
      status: "history",
      turnStatus: "completed",
      complete: true,
      items: [
        { kind: "user_message", parts: ["hi"], omittedContent: 1 },
        { kind: "agent_message", text: "done", phase: null },
        { kind: "omitted", type: "commandExecution" },
      ],
    });
    expect(methods).toEqual([
      "thread/read",
      "thread/turns/list",
      "thread/items/list",
      "thread/read",
    ]);
  });

  it.each([
    { thread: { thread: { ...thread, cwd: "/other" } } },
    { thread: { thread: { ...thread, projectId: "other" } } },
    { turns: { data: [{ id: "turn", status: "weird" }] } },
    { items: { data: [{ turnId: "other", item: items.data[1]!.item }] } },
    {
      items: {
        data: [
          {
            turnId: "turn",
            item: { id: "a", type: "agentMessage", text: "x".repeat(32769) },
          },
        ],
      },
    },
  ])("returns nothing for %#", async (replies) => {
    await expect(read(replies).result).resolves.toMatchObject({
      status: "unavailable",
      code: "HANDOFF_HISTORY_UNAVAILABLE",
    });
  });

  it("says a turn is missing only after the last page", async () => {
    await expect(read({ turns: { data: [] } }).result).resolves.toMatchObject({
      status: "refused",
      code: "HANDOFF_HISTORY_TURN_MISSING",
    });
  });

  it("refuses once the read is revoked", async () => {
    let calls = 0;
    const revoked = read({}, () => ++calls < 2);
    await expect(revoked.result).resolves.toMatchObject({
      status: "refused",
      code: "HANDOFF_HISTORY_READ_REVOKED",
    });
    expect(revoked.methods).toEqual(["thread/read"]);
  });

  it("bounds a cursor and refuses control characters", () => {
    expect(historyCursor("next")).toBe(true);
    for (const value of ["", "a\n", "x".repeat(4097), 1])
      expect(historyCursor(value)).toBe(false);
  });
});
