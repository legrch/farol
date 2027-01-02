import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { afterEach, describe, expect, it, vi } from "vitest";
import { behindSaveMillis } from "../call.ts";
import { Client } from "../client.ts";
import { Decoder, frame } from "../channel/frame.ts";
import { Ending } from "./ending.ts";
import type { NativeCoreLaunch } from "./launch.ts";
import type { BackendLifecycleObservation } from "./lifecycle.ts";
import { spawnCore } from "./spawn.ts";
import type { Json, Request } from "../wire.ts";

vi.mock("node:child_process", () => ({ spawn: vi.fn() }));

// A simulated child proves launch mapping and resource lifetime only. It does
// not prove native profile identity, actual process cleanup or Go admission.
function fixture(closeOnEnd = true) {
  const child = Object.assign(new EventEmitter(), {
    pid: 123,
    exitCode: null,
    signalCode: null,
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
    kill: vi.fn(() => true),
  });
  if (closeOnEnd)
    child.stdin.once("finish", () => child.emit("close", 0, null));
  vi.mocked(spawn).mockReturnValue(
    child as unknown as ChildProcessWithoutNullStreams,
  );
  const handshake = vi.spyOn(Client.prototype, "handshake").mockResolvedValue({
    protocolMajor: 1,
    protocolMinor: 0,
    buildId: "test",
    profileId: "profile",
    backendGeneration: "generation",
    capabilities: [],
    maxFrameBytes: 1048576,
  });
  const native: NativeCoreLaunch = {
    stateDirectory: "/private/state",
    home: "/Users/owner",
    ownerId: "owner",
    computerId: "computer",
  };
  return { child, handshake, native };
}

// A client over a framed in-memory peer that answers the handshake alone. It
// proves the client's rules, not what Go does.
function scripted(
  said: Readonly<Record<string, Json>> = {},
  observed?: (observation: BackendLifecycleObservation) => void,
  owned = true,
) {
  const child = Object.assign(new EventEmitter(), {
    pid: 123,
    exitCode: null,
    signalCode: null,
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
    kill: vi.fn(() => true),
  });
  const context = { profileId: "profile", backendGeneration: "backend" };
  const sent: Request[] = [];
  const reply = (
    request: Request,
    data: Json = {},
    refusal?: Readonly<{ status: "unavailable"; code: string }>,
  ) => {
    const { operationId } = request.params;
    child.stdout.write(
      frame({
        jsonrpc: "2.0",
        id: request.id,
        result: {
          ...(refusal ?? { status: "ok", data }),
          requestId: request.id,
          context,
          ...(operationId === undefined ? {} : { operationId }),
        },
      }),
    );
  };
  const decoder = new Decoder();
  child.stdin.on("data", (bytes: Buffer) =>
    decoder.push(bytes, (value) => {
      const request = value as Request;
      if (request.method !== "core.handshake") sent.push(request);
      else
        reply(request, {
          protocolMajor: 1,
          protocolMinor: 0,
          buildId: "build",
          ...context,
          capabilities: [],
          maxFrameBytes: 1048576,
          ...said,
        });
    }),
  );
  const client = new Client(
    child as unknown as ChildProcessWithoutNullStreams,
    owned,
    observed,
  );
  const connect = () =>
    client.handshake(
      {
        protocolMajor: 1,
        protocolMinor: 0,
        buildId: "build",
        profileId: "profile",
      },
      1000,
    );
  const asked = (method: string) =>
    sent.filter((request) => request.method === method);
  return { child, client, connect, sent, reply, asked };
}
async function connected(...given: Parameters<typeof scripted>) {
  const f = scripted(...given);
  await f.connect();
  return f;
}
const failure = (work: Promise<unknown>) =>
  work.then(
    () => undefined,
    (error: unknown) => error,
  );

afterEach(() => {
  vi.restoreAllMocks();
  vi.clearAllMocks();
  vi.useRealTimers();
});

describe("what the end of a connection leaves", () => {
  it("tells the loss first, then why, and closes the pipe in the same tick", async () => {
    const order: string[] = [];
    const f = await connected({}, ({ event }) => order.push(event));
    const end = f.child.stdin.end.bind(f.child.stdin);
    vi.spyOn(f.child.stdin, "end").mockImplementation((() => {
      order.push("pipe closed");
      return end();
    }) as typeof end);
    f.client.onLost(() => {
      expect(() => f.client.verifiedContext).toThrow("backend_unavailable");
      order.push("lost");
    });
    const waited = f.client
      .request("core.status", {})
      .catch(() => order.push("rejected"));
    f.child.stdout.emit("end");
    expect(order).toEqual(["lost", "failure", "pipe closed"]);
    await waited;
    expect(order.at(-1)).toBe("rejected");
  });

  it("tells the end once the exit is held and the cleanup is over", async () => {
    const f = await connected();
    const seen: unknown[] = [];
    f.client.onEnded(() => seen.push(f.client.ended, f.client.cleanupState));
    expect(f.client.ended).toBe(false);
    f.child.emit("close", 1, null);
    expect(seen).toEqual([]);
    await vi.waitFor(() => expect(seen).toEqual([true, "confirmed"]));
  });

  it("leaves no timer after a close, whatever was still awaited", async () => {
    vi.useFakeTimers();
    const f = await connected();
    f.child.stdin.once("finish", () => f.child.emit("close", 0, null));
    const lost = [
      // Past its limit and waiting for the question.
      f.client.request(
        "task.registry.edit",
        {},
        { operationId: "effect", timeoutMs: 1 },
      ),
    ].map(failure);
    await vi.advanceTimersByTimeAsync(behindSaveMillis + 1);
    expect(f.asked("core.status")).toHaveLength(1);
    lost.push(
      failure(f.client.request("task.registry.read", {})),
      // Its time is over, and its last turn has not come.
      failure(
        f.client.request(
          "chat.browser.next",
          { deadlineMillis: "1" },
          { timeoutMs: 1 },
        ),
      ),
    );
    vi.advanceTimersByTime(1);
    expect(vi.getTimerCount()).toBeGreaterThan(3);
    await f.client.close();
    for (const error of await Promise.all(lost))
      expect(error).toMatchObject({ state: "unknown", code: "client_closed" });
    await vi.advanceTimersByTimeAsync(0);
    expect(vi.getTimerCount()).toBe(0);
    expect(f.child.kill).not.toHaveBeenCalled();
  });

  it("lets go of a child that is not its own, and leaves it running", async () => {
    const f = await connected({}, undefined, false);
    await f.client.close();
    for (const [source, event] of [
      [f.child.stdout, "data"],
      [f.child.stderr, "data"],
      [f.child, "error"],
      [f.child, "close"],
    ] as const)
      expect(source.listenerCount(event)).toBe(0);
    expect(f.child.stdin.writableEnded).toBe(false);
    expect(f.child.kill).not.toHaveBeenCalled();
    expect(f.client.cleanupState).toBe("none");
  });

  it("refuses to end the start of a child that is not its own", async () => {
    const f = await connected({}, undefined, false);
    await expect(f.client.abandon()).rejects.toMatchObject({
      state: "refused",
      code: "backend_child_not_owned",
    });
    expect(f.child.kill).not.toHaveBeenCalled();
    expect(f.client.verifiedContext).toBeDefined();
    await f.client.close();
  });

  it("tells the loss before the requests end, and lets go of the child after both", () => {
    const order: string[] = [];
    const said = (what: string) => () => void order.push(what);
    const { child } = fixture(false);
    const ending = new Ending({
      child: child as unknown as ChildProcessWithoutNullStreams,
      owned: false,
      connected: () => true,
      calls: { size: 1, end: said("requests") },
      listeners: {
        tellLost: said("lost"),
        tellEnded: said("ended"),
        forgetEvents: said("events"),
      },
      pipe: { detach: said("pipe") },
      identity: undefined,
      observed: ({ event }) => order.push(event),
    });
    ending.fail("transport_failed");
    ending.fail("transport_failed");
    expect(order).toEqual(["lost", "failure", "requests", "pipe", "events"]);
  });
});

describe("the exit of the original child", () => {
  it.each([
    { exitCode: null, signal: "SIGTERM" as const },
    { exitCode: 0, signal: null },
    { exitCode: 17, signal: null },
  ])(
    "reports spontaneous original backend death ($exitCode/$signal) without qualifying shutdown",
    async ({ exitCode, signal }) => {
      const { child } = fixture(false);
      const diagnostic = vi.fn();
      const identity = {
        hostLifetimeId: "host-one",
        childLaunchId: "child-one",
      };
      const client = new Client(
        child as unknown as ChildProcessWithoutNullStreams,
        true,
        diagnostic,
        identity,
      );
      const decoder = new Decoder();
      child.stdin.on("data", (bytes: Buffer) =>
        decoder.push(bytes, (request: unknown) => {
          const original = request as { id: string };
          child.stdout.write(
            frame({
              jsonrpc: "2.0",
              id: original.id,
              result: {
                status: "ok",
                requestId: original.id,
                context: { profileId: "profile", backendGeneration: "backend" },
                data: {
                  protocolMajor: 1,
                  protocolMinor: 0,
                  buildId: "build",
                  profileId: "profile",
                  backendGeneration: "backend",
                  capabilities: [],
                  maxFrameBytes: 1048576,
                },
              },
            }),
          );
        }),
      );
      vi.mocked(Client.prototype.handshake).mockRestore();
      await client.handshake(
        {
          protocolMajor: 1,
          protocolMinor: 0,
          buildId: "build",
          profileId: "profile",
        },
        1000,
      );
      identity.hostLifetimeId = "mutated-host";
      child.stderr.write("private account transcript secret path");
      child.emit("close", exitCode, signal);
      expect(diagnostic.mock.calls[0]?.[0]).toEqual({
        source: "go-backend",
        phase: "active",
        event: "child-close",
        code: "backend_child_closed",
        state: "observed",
        exitCode,
        signal,
        forced: false,
        hostLifetimeId: "host-one",
        childLaunchId: "child-one",
      });
      expect(client.lifecycleObservations).toHaveLength(2);
      expect(Object.isFrozen(client.lifecycleObservations[0])).toBe(true);
      expect(JSON.stringify(diagnostic.mock.calls)).not.toMatch(
        /private|account|transcript|secret|path|mutated/,
      );
      await client.close();
      expect(child.kill).not.toHaveBeenCalled();
    },
  );

  it("records only the actual terminal fact for a quiescent requested close", async () => {
    const { native } = fixture();
    const diagnostic = vi.fn();
    const client = await spawnCore("/owned/backend", "profile", "test", 1000, {
      ...native,
      onLifecycleObservation: diagnostic,
    });
    expect(await client.closeAndObserve()).toEqual({
      exitCode: 0,
      signal: null,
      forced: false,
    });
    expect(
      diagnostic.mock.calls.map(([value]) => [
        value.phase,
        value.event,
        value.state,
      ]),
    ).toEqual([["closing", "child-close", "observed"]]);
    expect(diagnostic.mock.calls[0]?.[0].code).toBe(
      "backend_requested_clean_exit",
    );
  });

  it("retains UNKNOWN for a request still pending at requested close", async () => {
    const { child } = fixture();
    vi.mocked(Client.prototype.handshake).mockRestore();
    const diagnostic = vi.fn();
    const client = new Client(
      child as unknown as ChildProcessWithoutNullStreams,
      true,
      diagnostic,
    );
    const pending = expect(
      client.handshake(
        {
          protocolMajor: 1,
          protocolMinor: 0,
          buildId: "test",
          profileId: "profile",
        },
        1000,
      ),
    ).rejects.toMatchObject({ state: "unknown", code: "client_closed" });
    await client.close();
    await pending;
    expect(diagnostic.mock.calls[0]?.[0]).toMatchObject({
      phase: "closing",
      event: "failure",
      code: "client_closed",
      state: "outcome_unknown",
    });
  });

  it("preserves requested-close and cleanup UNKNOWN evidence through late close and throwing sink", async () => {
    vi.useFakeTimers();
    const { child, native } = fixture(false);
    const diagnostic = vi.fn<
      (observation: BackendLifecycleObservation) => void
    >(() => {
      throw new Error("private diagnostic failure");
    });
    const client = await spawnCore("/owned/backend", "profile", "test", 1000, {
      ...native,
      hostLifetimeId: "host-one",
      childLaunchId: "child-one",
      onLifecycleObservation: diagnostic,
    });
    const closing = expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_cleanup_unconfirmed",
    });
    await vi.advanceTimersByTimeAsync(6001);
    await closing;
    expect(
      diagnostic.mock.calls.map(([value]) => [
        value.phase,
        value.event,
        value.code,
      ]),
    ).toEqual([["closing", "cleanup-unknown", "backend_cleanup_unconfirmed"]]);
    child.emit("close", 0, null);
    expect(diagnostic.mock.calls[1]?.[0]).toMatchObject({
      phase: "closing",
      event: "child-close",
      exitCode: 0,
      signal: null,
      forced: true,
    });
    await expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_cleanup_unconfirmed",
    });
    expect(diagnostic).toHaveBeenCalledTimes(2);
    expect(child.kill).toHaveBeenCalledExactlyOnceWith("SIGKILL");
  });

  it("retains startup failure and sanitizes malformed terminal diagnostic facts", async () => {
    const { child } = fixture(false);
    const diagnostic = vi.fn();
    const client = new Client(
      child as unknown as ChildProcessWithoutNullStreams,
      true,
      diagnostic,
    );
    child.emit("error", new Error("private credential content"));
    expect(diagnostic.mock.calls[0]?.[0]).toMatchObject({
      phase: "startup",
      event: "failure",
      code: "backend_unavailable",
      state: "outcome_unknown",
    });
    child.emit("close", Number.NaN, "private signal content");
    expect(diagnostic.mock.calls[1]?.[0]).toMatchObject({
      phase: "startup",
      event: "child-close",
      state: "outcome_unknown",
      exitCode: null,
      signal: null,
    });
    expect(JSON.stringify(diagnostic.mock.calls)).not.toMatch(
      /private|credential/,
    );
    await client.close();
    expect(child.kill).not.toHaveBeenCalled();
  });

  it("isolates rejected async lifecycle diagnostics from original backend closure", async () => {
    const { child } = fixture(false);
    const diagnostic = vi.fn(async () => {
      throw new Error("private async diagnostic failure");
    });
    const client = new Client(
      child as unknown as ChildProcessWithoutNullStreams,
      true,
      diagnostic,
    );
    child.emit("close", 17, null);
    await client.close();
    await Promise.resolve();
    expect(diagnostic).toHaveBeenCalledTimes(2);
    expect(client.lifecycleObservations[0]).toMatchObject({
      phase: "startup",
      event: "child-close",
      exitCode: 17,
      signal: null,
    });
    expect(child.kill).not.toHaveBeenCalled();
  });

  it("retains the exact close event independently of mutable child status fields", async () => {
    const { child, native } = fixture();
    const client = await spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      native,
    );
    const observed = await client.closeAndObserve();
    expect(observed).toEqual({ exitCode: 0, signal: null, forced: false });
    expect(Object.isFrozen(observed)).toBe(true);
    Object.assign(child, { exitCode: 9, signalCode: "SIGTERM" });
    expect(await client.closeAndObserve()).toBe(observed);
    expect(child.kill).not.toHaveBeenCalled();
  });

  it("does not promote exitCode properties to an observed terminal event", async () => {
    const { child, native } = fixture(false);
    const client = await spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      native,
    );
    Object.assign(child, { exitCode: 0 });
    await expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_terminal_unobserved",
    });
    child.emit("close", 0, null);
    await expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_terminal_unobserved",
    });
    expect(child.kill).not.toHaveBeenCalled();
  });

  it("reports signal termination without converting it to normal exit", async () => {
    const { child, native } = fixture(false);
    const client = await spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      native,
    );
    child.emit("close", null, "SIGTERM");
    expect(await client.closeAndObserve()).toEqual({
      exitCode: null,
      signal: "SIGTERM",
      forced: false,
    });
  });

  it("retains a forced termination attempt even if the child later reports exit zero", async () => {
    vi.useFakeTimers();
    const { child, native } = fixture(false);
    const client = await spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      native,
    );
    const closing = client.closeAndObserve();
    await vi.advanceTimersByTimeAsync(4999);
    expect(child.kill).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(child.kill).toHaveBeenCalledExactlyOnceWith("SIGKILL");
    child.emit("close", 0, null);
    expect(await closing).toEqual({ exitCode: 0, signal: null, forced: true });
    await client.closeAndObserve();
    expect(child.kill).toHaveBeenCalledTimes(1);
  });

  it("keeps terminal timeout unknown after a late close event", async () => {
    vi.useFakeTimers();
    const { child, native } = fixture(false);
    const client = await spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      native,
    );
    const closing = expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_cleanup_unconfirmed",
    });
    await vi.advanceTimersByTimeAsync(6001);
    await closing;
    child.emit("close", 0, null);
    await expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_cleanup_unconfirmed",
    });
  });

  it("cannot observe an unowned process through cleanup", async () => {
    const { child } = fixture(false);
    const client = new Client(
      child as unknown as ChildProcessWithoutNullStreams,
    );
    await expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_child_not_owned",
    });
    expect(child.kill).not.toHaveBeenCalled();
    await client.close();
  });

  it("keeps an unknown child termination unknown", async () => {
    vi.useFakeTimers();
    const { native } = fixture(false);
    const client = await spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      native,
    );
    const closing = expect(client.close()).rejects.toMatchObject({
      code: "backend_cleanup_unconfirmed",
    });
    await vi.advanceTimersByTimeAsync(6001);
    await closing;
    expect(client.cleanupState).toBe("unknown");
    expect(spawn).toHaveBeenCalledTimes(1);
  });
});
