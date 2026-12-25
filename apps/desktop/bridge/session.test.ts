import { describe, expect, it, vi } from "vitest";
import { ContextSessionBridge } from "./session";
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

const callbacks = () => ({ view: vi.fn() });

const job = { job: "7" };

const restored = {
  status: "reconciled",
  unresolved: 0,
  held: false,
  views: [],
  swept: [],
};

describe("context session bridge", () => {
  it("takes the result of the job a call started", async () => {
    const go = core(() => job);
    const bridge = new ContextSessionBridge(go.client, callbacks());
    void bridge.poll();
    const result = bridge.restore(["t"], true, "m");
    await vi.waitFor(() => expect(go.calls).toHaveLength(1));
    expect(go.calls[0]).toEqual({
      method: "chat.session.restore",
      body: { tasks: [{ task: "t" }], loaded: true, model: "m" },
    });
    go.push({ done: { job: "7", restored } });
    expect(await result).toEqual({ status: "done", value: restored });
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
    answer = { status: "unknown", code: "context_session_close_unconfirmed" };
    expect(await bridge.delete("t", "m")).toMatchObject({ status: "lost" });
    answer = new BridgeError("unknown", "response_timeout");
    expect(await bridge.delete("t", "m")).toMatchObject({ status: "lost" });
    answer = new BridgeError("refused", "invalid_deadline");
    expect(await bridge.delete("t", "m")).toMatchObject({ status: "refused" });

    answer = job;
    const open = bridge.delete("t", "m");
    await vi.waitFor(() => expect(go.calls).toHaveLength(6));
    go.push(new Error("closed"));
    expect(await open).toEqual({
      status: "lost",
      code: "context_session_channel_lost",
    });
    expect(await bridge.restore([], false, "m")).toMatchObject({
      status: "lost",
    });
    expect(go.calls).toHaveLength(6);
  });

  it("asks again what a busy server did not take", async () => {
    let refused = false;
    const go = core(() => {
      if (refused) return job;
      refused = true;
      return { status: "refused", code: "backpressure" };
    });
    const bridge = new ContextSessionBridge(go.client, callbacks());
    void bridge.poll();
    const result = bridge.restore([], true, "m");
    await vi.waitFor(() => expect(go.calls).toHaveLength(2));
    expect(go.calls[1]).toEqual(go.calls[0]);
    go.push({ done: { job: "7", restored } });
    await expect(result).resolves.toMatchObject({ status: "done" });
  });

  it("sends nothing more once closed during a pause", async () => {
    const go = core(() => ({ status: "refused", code: "backpressure" }));
    const bridge = new ContextSessionBridge(go.client, callbacks());
    const deleted = bridge.delete("t", "m");
    await vi.waitFor(() => expect(go.calls).toHaveLength(1));
    await bridge.close();
    await expect(deleted).resolves.toEqual({
      status: "refused",
      code: "backpressure",
    });
    expect(go.calls).toHaveLength(1);
  });
});
