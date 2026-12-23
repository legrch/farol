import { describe, expect, it } from "vitest";
import {
  PersistentCodexHandoff,
  type HandoffHost,
  type HandoffJournal,
  type HandoffRecord,
} from "../../src/modules/chat/app/service/codex";

const dispatchId = "41949674-c1e4-4a73-9098-4d31da6e7aaa";
const threadId = "bca9bd38-e20c-4c0c-89e3-542de18b33bc";
const turnId = "df7243fd-1d1c-4fef-b76c-57bbdeae226a";
const workspace = {
  root: "/fixture/writer",
  device: "1",
  inode: "2",
  gitCommonDirectory: "/fixture/project/.git",
  project: {
    root: "/fixture/project",
    device: "1",
    inode: "3",
    gitCommonDirectory: "/fixture/project/.git",
  },
  execution: {
    sandbox: "read-only" as const,
    approvalPolicy: "on-request" as const,
  },
};
const record: HandoffRecord = {
  requestDigest: "fixture",
  workspaceId: "writer",
  workspace,
  projectId: "saved-project",
  threadId,
  turnId,
  threadIntent: true,
  turnIntent: true,
};
const selection = {
  workspaceId: "writer",
  projectId: "saved-project",
  threadId,
};

// In-memory authority/journal/provider only: no native host, files or inference.
function fixture() {
  let time = 1000;
  const controller = new AbortController();
  const calls: Array<{ method: string; deadlineAt?: number }> = [];
  let after: (method: string) => void | Promise<void> = () => {};
  let pageTurns = false;
  let pageItems = false;
  let completed = false;
  let journalReads = 0;
  let authorityReads = 0;
  let afterJournal: (count: number) => void = () => {};
  let afterAuthority: (count: number) => void = () => {};
  const forbidden = async (): Promise<never> => {
    throw Error("READ_MUST_NOT_MUTATE");
  };
  const journal: HandoffJournal = {
    read: async () => {
      afterJournal(++journalReads);
      return record;
    },
    reserve: forbidden,
    claimThread: forbidden,
    recordThread: forbidden,
    claimTurn: forbidden,
    recordTurn: forbidden,
    claimMessage: forbidden,
    readMessage: forbidden,
    recordMessage: forbidden,
  };
  const host: HandoffHost = {
    async request(method, raw, deadlineAt) {
      calls.push({
        method,
        ...(deadlineAt === undefined ? {} : { deadlineAt }),
      });
      const params = raw as { cursor?: string | null };
      let value: unknown;
      if (method === "project/list")
        value = {
          data: [
            { id: "saved-project", roots: [{ path: workspace.project.root }] },
          ],
          nextCursor: null,
        };
      else if (method === "thread/read")
        value = {
          thread: {
            id: threadId,
            projectId: "saved-project",
            cwd: workspace.root,
            model: "fixture-model",
            name: "Fixture",
            status: { type: "active", activeFlags: ["waitingOnApproval"] },
          },
        };
      else if (method === "thread/turns/list")
        value =
          pageTurns && params.cursor === null
            ? {
                data: [{ id: "other-turn", status: "completed" }],
                nextCursor: "next",
              }
            : {
                data: [
                  {
                    id: turnId,
                    status: completed ? "completed" : "inProgress",
                  },
                ],
                nextCursor: null,
              };
      else if (method === "thread/items/list")
        value = {
          data: [
            {
              turnId,
              item: {
                id: "final-item",
                type: "agentMessage",
                phase: "final_answer",
                text: "EXACT_FIXTURE_RESULT",
              },
            },
          ],
          nextCursor: pageItems && params.cursor === null ? "next" : null,
        };
      else if (method === "model/list")
        value = {
          data: [],
          nextCursor: pageItems && params.cursor === undefined ? "next" : null,
        };
      else throw Error("READ_METHOD_UNEXPECTED");
      await after(method);
      return value;
    },
  };
  const service = new PersistentCodexHandoff(
    {
      resolve: async () => {
        afterAuthority(++authorityReads);
        return workspace;
      },
    },
    host,
    journal,
    { digest: () => "fixture", digestMessage: () => "fixture" },
    5000,
    { run: forbidden },
    () => time,
    threadId,
  );
  const context = { signal: controller.signal, deadlineAt: 2000 };
  const call = (kind: "status" | "result" | "observe") =>
    kind === "observe"
      ? service.observe(selection, context)
      : service[kind](dispatchId, context);
  return {
    service,
    context,
    controller,
    calls,
    call,
    expire: () => {
      time = 2000;
    },
    onResponse: (action: (method: string) => void | Promise<void>) => {
      after = action;
    },
    onJournal: (action: (count: number) => void) => {
      afterJournal = action;
    },
    onAuthority: (action: (count: number) => void) => {
      afterAuthority = action;
    },
    setPages: () => {
      pageTurns = true;
    },
    setCompleted: () => {
      completed = true;
    },
    setItemPages: () => {
      pageItems = true;
    },
  };
}

for (const kind of ["status", "result", "observe"] as const) {
  describe(`${kind} read admission`, () => {
    it.each(["abort", "expiry"])(
      "starts no provider read after %s",
      async (reason) => {
        const f = fixture();
        if (reason === "abort") f.controller.abort();
        else f.expire();
        expect(await f.call(kind)).not.toHaveProperty("text");
        expect(f.calls).toEqual([]);
      },
    );
    it("carries the same absolute deadline on every provider read", async () => {
      const f = fixture();
      const result = await f.call(kind);
      expect(result.status).toBe(
        kind === "observe"
          ? "observed"
          : kind === "result"
            ? "running"
            : "known",
      );
      expect(f.calls.length).toBeGreaterThan(0);
      expect(f.calls.every((call) => call.deadlineAt === 2000)).toBe(true);
      expect(
        f.calls.every((call) =>
          [
            "project/list",
            "thread/read",
            "thread/turns/list",
            "thread/items/list",
          ].includes(call.method),
        ),
      ).toBe(true);
    });
    it.each([NaN, Infinity, -1, Number.MAX_SAFE_INTEGER + 1])(
      "refuses invalid deadline %s before provider reads",
      async (deadlineAt) => {
        const f = fixture();
        const result =
          kind === "observe"
            ? await f.service.observe(selection, { deadlineAt })
            : await f.service[kind](dispatchId, { deadlineAt });
        expect(result.status).not.toBe(
          kind === "observe" ? "observed" : "known",
        );
        expect(f.calls).toEqual([]);
      },
    );
  });
}

describe("no extra read or disclosure after admission ends between awaits", () => {
  it.each(["abort", "expiry"])(
    "stops status after thread/read %s",
    async (reason) => {
      const f = fixture();
      f.onResponse((method) => {
        if (method === "thread/read")
          reason === "abort" ? f.controller.abort() : f.expire();
      });
      expect(await f.call("status")).toEqual({
        status: "outcome_unknown",
        dispatchId,
      });
      expect(f.calls.map((call) => call.method)).toEqual(["thread/read"]);
    },
  );
  it("stops status pagination after the first page expires", async () => {
    const f = fixture();
    f.setPages();
    f.onResponse((method) => {
      if (method === "thread/turns/list") f.expire();
    });
    expect(await f.call("status")).toEqual({
      status: "outcome_unknown",
      dispatchId,
    });
    expect(f.calls.map((call) => call.method)).toEqual([
      "thread/read",
      "thread/turns/list",
    ]);
  });
  it("stops observation after project enumeration aborts", async () => {
    const f = fixture();
    f.onResponse((method) => {
      if (method === "project/list") f.controller.abort();
    });
    expect(await f.call("observe")).toMatchObject({ status: "refused" });
    expect(f.calls.map((call) => call.method)).toEqual(["project/list"]);
  });
  it("stops observation before turns after thread/read expires", async () => {
    const f = fixture();
    f.onResponse((method) => {
      if (method === "thread/read") f.expire();
    });
    expect(await f.call("observe")).toMatchObject({ status: "refused" });
    expect(f.calls.map((call) => call.method)).toEqual([
      "project/list",
      "thread/read",
    ]);
  });
  it("stops after journal revocation before resolving provider state", async () => {
    const f = fixture();
    f.onJournal(() => f.controller.abort());
    expect(await f.call("status")).toEqual({
      status: "outcome_unknown",
      dispatchId,
    });
    expect(f.calls).toEqual([]);
  });
  it("does not publish the last status after final physical revalidation aborts", async () => {
    const f = fixture();
    f.onAuthority((count) => {
      if (count === 2) f.controller.abort();
    });
    expect(await f.call("status")).toEqual({
      status: "outcome_unknown",
      dispatchId,
    });
  });
  it("never publishes final content after an item response revokes admission", async () => {
    const f = fixture();
    f.setCompleted();
    f.onResponse((method) => {
      if (method === "thread/items/list") f.controller.abort();
    });
    expect(await f.call("result")).toEqual({
      status: "outcome_unknown",
      dispatchId,
    });
    expect(
      f.calls.filter((call) => call.method === "thread/items/list"),
    ).toHaveLength(1);
  });
  it("stops result pagination after item admission expires", async () => {
    const f = fixture();
    f.setCompleted();
    f.setItemPages();
    f.onResponse((method) => {
      if (method === "thread/items/list") f.expire();
    });
    expect(await f.call("result")).toEqual({
      status: "outcome_unknown",
      dispatchId,
    });
    expect(
      f.calls.filter((call) => call.method === "thread/items/list"),
    ).toHaveLength(1);
  });
  it("does not publish a result after the final authority read expires", async () => {
    const f = fixture();
    f.setCompleted();
    f.onAuthority((count) => {
      if (count === 4) f.expire();
    });
    expect(await f.call("result")).toEqual({
      status: "outcome_unknown",
      dispatchId,
    });
  });
  it("does not perform final authority reads after the result journal aborts", async () => {
    const f = fixture();
    f.setCompleted();
    f.onJournal((count) => {
      if (count === 2) f.controller.abort();
    });
    let reads = 0;
    f.onAuthority(() => {
      reads++;
    });
    expect(await f.call("result")).toEqual({
      status: "outcome_unknown",
      dispatchId,
    });
    expect(reads).toBe(2);
    expect(f.calls.map((call) => call.method)).toEqual([
      "thread/read",
      "thread/turns/list",
    ]);
  });
});

describe("merged model catalogue read lifetime", () => {
  const read = (
    f: ReturnType<typeof fixture>,
    fresh = true,
    context: Parameters<PersistentCodexHandoff["readModels"]>[2] = f.context,
  ) => f.service.readModels("writer", fresh, context);

  it.each(["abort", "expiry"] as const)(
    "starts no model read after %s",
    async (reason) => {
      const f = fixture();
      if (reason === "abort") f.controller.abort();
      else f.expire();
      expect(await read(f)).toMatchObject({ status: "unavailable" });
      expect(f.calls).toEqual([]);
    },
  );

  it.each(["abort", "expiry"] as const)(
    "stops model pagination after %s",
    async (reason) => {
      const f = fixture();
      f.setItemPages();
      f.onResponse(() => {
        if (reason === "abort") f.controller.abort();
        else f.expire();
      });
      expect(await read(f)).toMatchObject({ status: "unavailable" });
      expect(f.calls).toEqual([{ method: "model/list", deadlineAt: 2000 }]);
    },
  );

  it("does not disclose the display cache after caller cancellation", async () => {
    const f = fixture();
    expect(await read(f)).toMatchObject({ status: "ready" });
    f.controller.abort();
    expect(await read(f, false)).toMatchObject({ status: "unavailable" });
    expect(f.calls).toEqual([{ method: "model/list", deadlineAt: 2000 }]);
  });

  it.each([NaN, -1, 0, 1.5])(
    "rejects invalid/expired model read deadline %s before provider reads",
    async (deadlineAt) => {
      const f = fixture();
      expect(await read(f, true, { deadlineAt })).toMatchObject({
        status: "unavailable",
      });
      expect(f.calls).toEqual([]);
    },
  );
});
