import { describe, expect, it, vi } from "vitest";
import { ContextSessionBridge, type ContextSessionCallbacks } from "./session";
import { BridgeError } from "./errors";

const context = { profileId: "profile", backendGeneration: "1" };

type Call = Readonly<{ method: string; body: Record<string, unknown> }>;

// Go: `answer` says what each call gets; `items` is what the poll hands out.
function core(answer: (call: Call) => unknown) {
  const calls: Call[] = [];
  const items: unknown[] = [];
  let wake = (): void => {};
  const request = vi.fn(
    async (
      method: string,
      body: Record<string, unknown>,
      options: { id: string; operationId?: string },
    ) => {
      let data: unknown;
      if (method === "chat.session.next") {
        while (items.length === 0) {
          await new Promise<void>((resolve) => (wake = resolve));
        }
        data = items.shift();
      } else {
        calls.push({ method, body });
        data = answer({ method, body });
      }
      if (data instanceof Error) throw data;
      const failure = data as { status?: string; code?: string };
      return {
        requestId: options.id,
        operationId: options.operationId,
        context,
        ...(failure?.status === "refused" || failure?.status === "unknown"
          ? failure
          : { status: "ok", data: data ?? {} }),
      };
    },
  );
  const push = (item: unknown) => {
    items.push(item);
    wake();
  };
  return {
    client: { request, verifiedContext: context } as never,
    calls,
    push,
  };
}

const callbacks = (ask: ContextSessionCallbacks["ask"] = async () => ({})) => ({
  ask,
  view: vi.fn(),
  lost: vi.fn(),
});

const job = { job: "7" };

describe("context session bridge", () => {
  it("sends a history in parts and takes the result of the job", async () => {
    const go = core(({ method }) =>
      method === "chat.session.source.open"
        ? { upload: "3" }
        : method === "chat.session.compact"
          ? job
          : {},
    );
    const bridge = new ContextSessionBridge(go.client, callbacks());
    void bridge.poll();
    const history = ["x".repeat(300 * 1024)];
    const result = bridge.compact({
      thread: "t",
      turn: "u",
      model: "m",
      boundary: "b",
      variant: "streamed_compaction_item",
      history,
    });
    await vi.waitFor(() =>
      expect(go.calls.at(-1)?.method).toBe("chat.session.compact"),
    );
    go.push({ done: { job: "7", compacted: { code: "X" } } });
    expect(await result).toEqual({ status: "done", value: { code: "X" } });
    expect(go.calls.map((call) => call.method)).toEqual([
      "chat.session.source.open",
      "chat.session.source.part",
      "chat.session.source.part",
      "chat.session.compact",
    ]);
    const sent = go.calls
      .slice(1, 3)
      .map((call) => Buffer.from(String(call.body.data), "base64"));
    expect(Buffer.concat(sent).toString()).toBe(JSON.stringify(history));
  });

  it("refuses a history over the upload bound without a call", async () => {
    const go = core(() => ({}));
    const bridge = new ContextSessionBridge(go.client, callbacks());
    expect(
      await bridge.compact({
        thread: "t",
        turn: "u",
        model: "m",
        boundary: "b",
        variant: "streamed_compaction_item",
        history: ["x".repeat(2 * 1024 * 1024)],
      }),
    ).toEqual({ status: "refused", code: "context_upload_refused" });
    expect(go.calls).toEqual([]);
  });

  it("keeps a failed job and a lost channel apart from a refusal", async () => {
    let answer: unknown = job;
    const go = core(() => answer);
    const seen = callbacks();
    const bridge = new ContextSessionBridge(go.client, seen);
    void bridge.poll();

    // The result may arrive before the job number was read.
    go.push({ done: { job: "7", failed: true } });
    await new Promise((resolve) => setTimeout(resolve, 5));
    expect(await bridge.restore([], false, "m")).toEqual({
      status: "lost",
      code: "context_session_job_failed",
    });
    go.push({ view: { task: "t", epoch: "1", phase: "active" } });
    await vi.waitFor(() => expect(seen.view).toHaveBeenCalledTimes(1));

    answer = { status: "refused", code: "context_session_closing" };
    expect(await bridge.delete("t", "m")).toEqual({
      status: "refused",
      code: "context_session_closing",
    });
    answer = { status: "unknown", code: "context_note_unconfirmed" };
    expect(await bridge.deliver("c")).toMatchObject({ status: "lost" });
    answer = new BridgeError("unknown", "response_timeout");
    expect(await bridge.deliver("c")).toMatchObject({ status: "lost" });
    answer = new BridgeError("refused", "invalid_deadline");
    expect(await bridge.deliver("c")).toMatchObject({ status: "refused" });

    answer = job;
    const open = bridge.confirm({
      thread: "t",
      turn: "u",
      model: "m",
      signal: "thread_compacted",
    });
    await vi.waitFor(() =>
      expect(go.calls.at(-1)?.method).toBe("chat.session.confirm"),
    );
    go.push(new Error("closed"));
    expect(await open).toEqual({
      status: "lost",
      code: "context_session_channel_lost",
    });
    expect(seen.lost).toHaveBeenCalledTimes(1);
    expect(await bridge.drain()).toMatchObject({ status: "lost" });
  });

  it("answers an ask with its history, its record and its output", async () => {
    const history = ["kept"];
    const bytes = Buffer.from(JSON.stringify(history));
    let noted: unknown = {};
    const go = core(({ method }) =>
      method === "chat.session.source.read"
        ? { data: bytes.toString("base64") }
        : method === "chat.session.source.open"
          ? { upload: "4" }
          : method === "chat.session.note"
            ? noted
            : {},
    );
    const granted: boolean[] = [];
    const bridge = new ContextSessionBridge(
      go.client,
      callbacks(async (ask, link) => {
        if (ask.kind === "dispose") throw new Error("no page");
        expect(await link.history()).toEqual(history);
        granted.push(await link.note({ url: "https://chatgpt.com/c/1" }));
        return {
          state: "completed",
          output: { output: "out", facts: { receipts: [] } },
        };
      }),
    );
    void bridge.poll();
    const answers = () =>
      go.calls.filter((call) => call.method === "chat.session.answer");

    go.push({ ask: { ask: "1", kind: "submit", length: bytes.length } });
    await vi.waitFor(() => expect(answers()).toHaveLength(1));
    expect(answers()[0]!.body).toEqual({
      ask: "1",
      state: "completed",
      upload: "4",
    });
    noted = { status: "refused", code: "context_note_refused" };
    go.push({ ask: { ask: "2", kind: "submit", length: bytes.length } });
    await vi.waitFor(() => expect(answers()).toHaveLength(2));
    expect(granted).toEqual([true, false]);
    go.push({ ask: { ask: "3", kind: "dispose" } });
    await vi.waitFor(() => expect(answers()).toHaveLength(3));
    expect(answers()[2]!.body).toEqual({ ask: "3", failed: true });
  });

  it("asks again what a busy server did not take, and runs the page once", async () => {
    const bytes = Buffer.from(JSON.stringify(["kept"]));
    const refusedOnce = new Set([
      "chat.session.source.read",
      "chat.session.note",
      "chat.session.source.part",
      "chat.session.answer",
      "chat.session.restore",
    ]);
    const go = core(({ method }) =>
      refusedOnce.delete(method)
        ? { status: "refused", code: "backpressure" }
        : method === "chat.session.source.read"
          ? { data: bytes.toString("base64") }
          : method === "chat.session.source.open"
            ? { upload: "4" }
            : method === "chat.session.restore"
              ? job
              : {},
    );
    let pages = 0;
    const seen = callbacks(async (_ask, link) => {
      pages += 1;
      expect(await link.history()).toEqual(["kept"]);
      expect(await link.note({})).toBe(true);
      return { state: "completed", output: { output: "o", facts: {} } };
    });
    const bridge = new ContextSessionBridge(go.client, seen);
    void bridge.poll();
    go.push({ ask: { ask: "1", kind: "submit", length: bytes.length } });
    const sent = (method: string) =>
      go.calls.filter((call) => call.method === method);
    await vi.waitFor(
      () => expect(sent("chat.session.answer")).toHaveLength(2),
      { timeout: 5_000 },
    );
    // The same answer with the same upload, and the page was run once.
    const [first, second] = sent("chat.session.answer");
    expect(second!.body).toEqual(first!.body);
    expect(pages).toBe(1);
    const restored = bridge.restore([], true, "m");
    await vi.waitFor(
      () => expect(sent("chat.session.restore")).toHaveLength(2),
      { timeout: 5_000 },
    );
    go.push({
      done: {
        job: "7",
        restored: {
          status: "reconciled",
          unresolved: 0,
          held: false,
          views: [],
          swept: [],
        },
      },
    });
    await expect(restored).resolves.toMatchObject({ status: "done" });
    expect(refusedOnce.size).toBe(0);
    expect(seen.lost).not.toHaveBeenCalled();
  });

  it.each([
    ["is never taken", { status: "refused", code: "backpressure" }],
    ["has no reply", { status: "unknown", code: "response_timeout" }],
  ])("ends the channel when an answer %s", async (_name, failure) => {
    const go = core(({ method }) =>
      method === "chat.session.answer"
        ? failure
        : method === "chat.session.restore"
          ? job
          : {},
    );
    const seen = callbacks();
    const bridge = new ContextSessionBridge(go.client, seen);
    void bridge.poll();
    const waiting = bridge.restore([], true, "m");
    go.push({ ask: { ask: "1", kind: "dispose" } });
    await expect(waiting).resolves.toEqual({
      status: "lost",
      code: "context_session_channel_lost",
    });
    expect(seen.lost).toHaveBeenCalledTimes(1);
  });

  it("keeps the channel when Go no longer waits for an answer", async () => {
    const go = core(({ method }) =>
      method === "chat.session.answer"
        ? { status: "refused", code: "context_ask_unknown" }
        : {},
    );
    const seen = callbacks();
    const bridge = new ContextSessionBridge(go.client, seen);
    void bridge.poll();
    go.push({ ask: { ask: "1", kind: "dispose" } });
    await vi.waitFor(() => expect(go.calls).toHaveLength(1));
    await expect(bridge.deliver("c")).resolves.toMatchObject({
      status: "done",
    });
    expect(seen.lost).not.toHaveBeenCalled();
  });

  it("finishes one chat while another is still uploading", async () => {
    let release = (): void => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    const started: string[] = [];
    const go = core(({ method, body }) => {
      if (method === "chat.session.source.open") {
        return { upload: String(body.key) === "slow" ? "1" : "2" };
      }
      if (method === "chat.session.compact") {
        started.push(String(body.thread));
        return { job: String(body.upload) };
      }
      return {};
    });
    const request = go.client as unknown as {
      request: (method: string, body: Record<string, unknown>) => unknown;
    };
    const answered = request.request;
    request.request = async (method, body, ...rest: []) => {
      if (method === "chat.session.source.part" && body.upload === "1") {
        await held;
      }
      return (answered as (...args: unknown[]) => unknown)(
        method,
        body,
        ...rest,
      );
    };
    const bridge = new ContextSessionBridge(go.client, callbacks());
    void bridge.poll();
    const compact = (thread: string) =>
      bridge.compact({
        thread,
        turn: "u",
        model: "m",
        boundary: "b",
        variant: "streamed_compaction_item",
        history: [thread],
      });
    const slow = compact("slow");
    const quick = compact("quick");
    await vi.waitFor(() => expect(started).toEqual(["quick"]));
    go.push({ done: { job: "2", compacted: {} } });
    await expect(quick).resolves.toMatchObject({ status: "done" });
    release();
    await vi.waitFor(() => expect(started).toEqual(["quick", "slow"]));
    go.push({ done: { job: "1", compacted: {} } });
    await expect(slow).resolves.toMatchObject({ status: "done" });
  });

  it("sends nothing more once closed during a pause", async () => {
    const go = core(() => ({ status: "refused", code: "backpressure" }));
    const bridge = new ContextSessionBridge(go.client, callbacks());
    const delivered = bridge.deliver("c");
    await vi.waitFor(() => expect(go.calls).toHaveLength(1));
    await bridge.close();
    await expect(delivered).resolves.toEqual({
      status: "refused",
      code: "backpressure",
    });
    expect(go.calls).toHaveLength(1);
  });
});
