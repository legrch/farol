import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { BridgeError, RequestNotSentError } from "../bridge/client";
import type { Json, Outcome } from "../bridge/wire";
import { ConnectorMember } from "./member";

const context = { profileId: "profile", backendGeneration: "backend" };
const ok = (data: Json = {}): Outcome => ({
  status: "ok",
  requestId: "member",
  context,
  data,
});
const refused: Outcome = {
  status: "refused",
  requestId: "member",
  context,
  code: "COMPUTER_MCP_LIFECYCLE_REVOKED",
};

function fixture() {
  const request = vi.fn(
    async (
      _method: string,
      _body: Json,
      _options?: { timeoutMs?: number },
    ): Promise<Outcome> => ok(),
  );
  return { request, client: { request } };
}

async function joined() {
  const f = fixture();
  const member = await ConnectorMember.join(f.client, "a".repeat(64));
  return { ...f, member };
}

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe("a connector member", () => {
  it("joins with the digest of its launch file, and leaves with what it left unresolved", async () => {
    const f = await joined();
    await f.member.leave({ effectsUnresolved: true });
    expect(f.request.mock.calls).toEqual([
      [
        "computer.member.join",
        { digest: "a".repeat(64) },
        { timeoutMs: 10_000 },
      ],
      [
        "computer.member.leave",
        { effectsUnresolved: true },
        { timeoutMs: 10_000 },
      ],
    ]);
  });

  it("is no member when the join is refused", async () => {
    const f = fixture();
    f.request.mockResolvedValue(refused);
    await expect(
      ConnectorMember.join(f.client, "a".repeat(64)),
    ).rejects.toMatchObject({
      state: "refused",
      code: "COMPUTER_MCP_LIFECYCLE_REVOKED",
    });
  });

  it("says that a refused leave did not happen", async () => {
    const f = await joined();
    f.request.mockResolvedValue(refused);
    await expect(
      f.member.leave({ effectsUnresolved: false }),
    ).rejects.toMatchObject({ state: "refused" });
  });

  const busy: Outcome = { ...refused, code: "COMPUTER_MCP_MEMBER_BUSY" };

  it("asks to leave again while its own call is still under way there", async () => {
    const f = await joined();
    f.request.mockResolvedValueOnce(busy).mockResolvedValueOnce(busy);
    const leaving = f.member.leave({ effectsUnresolved: true });
    await vi.advanceTimersByTimeAsync(249);
    expect(f.request).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(251);
    await leaving;
    expect(f.request.mock.calls.slice(1)).toEqual(
      Array(3).fill([
        "computer.member.leave",
        { effectsUnresolved: true },
        { timeoutMs: 10_000 },
      ]),
    );
  });

  it("gives up on a leave that stays busy", async () => {
    const f = await joined();
    f.request.mockResolvedValue(busy);
    const leaving = expect(
      f.member.leave({ effectsUnresolved: false }),
    ).rejects.toMatchObject({ code: "COMPUTER_MCP_MEMBER_BUSY" });
    await vi.advanceTimersByTimeAsync(2_000);
    await leaving;
    expect(f.request).toHaveBeenCalledTimes(10);
  });

  it("asks again while there is no Stop, and waits longer than Go holds the read", async () => {
    const f = await joined();
    const stopped = vi.fn();
    f.request
      .mockResolvedValueOnce(ok({ stopping: false }))
      .mockResolvedValueOnce(ok({ stopping: false }))
      .mockResolvedValueOnce(ok({ stopping: true }));
    await expect(f.member.isStopping()).resolves.toBe(false);
    await f.member.watch(stopped);
    expect(stopped).toHaveBeenCalledTimes(1);
    await expect(f.member.isStopping()).resolves.toBe(true);
    expect(f.request.mock.calls.slice(1)).toEqual(
      Array(3).fill(["computer.member.observe", {}, { timeoutMs: 30_000 }]),
    );
  });

  it.each([
    ["rejects", async () => Promise.reject(new Error("closed"))],
    ["is refused", async () => refused],
    ["holds no answer", async () => ok({})],
    ["holds another answer", async () => ok({ stopping: "no" })],
  ] as const)("takes a read that %s for a Stop", async (_name, read) => {
    const f = await joined();
    const stopped = vi.fn();
    f.request.mockImplementationOnce(read);
    await f.member.watch(stopped);
    expect(stopped).toHaveBeenCalledTimes(1);
    await expect(f.member.isStopping()).resolves.toBe(true);
  });

  it("asks a read nobody was asked again, after a wait", async () => {
    const f = await joined();
    const stopped = vi.fn();
    f.request
      .mockRejectedValueOnce(new RequestNotSentError())
      .mockRejectedValueOnce(
        new RequestNotSentError("request_deadline_expired"),
      )
      .mockResolvedValueOnce({
        status: "unavailable",
        requestId: "member",
        context,
        code: "handler_backpressure",
      })
      .mockResolvedValueOnce(ok({ stopping: false }))
      .mockResolvedValueOnce(ok({ stopping: true }));
    const watching = f.member.watch(stopped);
    await vi.advanceTimersByTimeAsync(249);
    expect(f.request).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(501);
    await watching;
    expect(f.request).toHaveBeenCalledTimes(6);
    expect(stopped).toHaveBeenCalledTimes(1);
  });

  it("asks no more once it closes during that wait", async () => {
    const f = await joined();
    const stopped = vi.fn();
    f.request.mockRejectedValue(new RequestNotSentError());
    const watching = f.member.watch(stopped);
    await vi.advanceTimersByTimeAsync(100);
    f.member.closeHandlers();
    await vi.advanceTimersByTimeAsync(250);
    await watching;
    expect(f.request).toHaveBeenCalledTimes(2);
    expect(stopped).not.toHaveBeenCalled();
  });

  it("takes an ended connection for a Stop at once", async () => {
    const f = await joined();
    const stopped = vi.fn();
    f.request.mockRejectedValue(
      new BridgeError("unavailable", "connector_unavailable"),
    );
    await f.member.watch(stopped);
    expect(stopped).toHaveBeenCalledTimes(1);
    expect(f.request).toHaveBeenCalledTimes(2);
  });

  it("hears nothing more once it closes", async () => {
    const f = await joined();
    const stopped = vi.fn();
    f.request.mockImplementationOnce(async () => {
      f.member.closeHandlers();
      throw new Error("closed");
    });
    await f.member.watch(stopped);
    expect(stopped).not.toHaveBeenCalled();
  });

  it("waits for the handlers under way and starts none after closing", async () => {
    const f = await joined();
    const done = f.member.enterHandler()!;
    f.member.closeHandlers();
    expect(f.member.enterHandler()).toBeNull();
    let drained = false;
    const waiting = f.member.waitForHandlers().then(() => (drained = true));
    await vi.advanceTimersByTimeAsync(100);
    expect(drained).toBe(false);
    done();
    done();
    await vi.advanceTimersByTimeAsync(25);
    await waiting;
    expect(drained).toBe(true);
  });

  it("does not call a handler that outlives the wait drained", async () => {
    const f = await joined();
    f.member.enterHandler();
    const waiting = expect(f.member.waitForHandlers(100)).rejects.toThrow(
      "COMPUTER_MCP_HANDLERS_UNVERIFIED",
    );
    await vi.advanceTimersByTimeAsync(150);
    await waiting;
  });
});
