import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Client } from "./client.ts";
import { Decoder, frame } from "./frame.ts";
import { ReadExpiredError } from "./errors.ts";
import type { Json, Request } from "./wire.ts";

// A client over a framed in-memory peer that answers the handshake alone. It
// proves the client's rules, not what Go does.
function scripted() {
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
        });
    }),
  );
  const client = new Client(
    child as unknown as ChildProcessWithoutNullStreams,
    true,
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
async function connected() {
  const f = scripted();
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

afterEach(() => {
  vi.restoreAllMocks();
  vi.clearAllMocks();
  vi.useRealTimers();
});

describe("response correlation evidence", () => {
  const read = "task.registry.read";
  function expectFailure(
    client: Client,
    lane: string,
    mismatch: string,
    detail: Record<string, string> = {},
  ) {
    expect(client.lifecycleObservations).toStrictEqual([
      {
        source: "go-backend",
        event: "failure",
        phase: "active",
        code: "crossed_response_context",
        state: "outcome_unknown",
        correlation: { lane, mismatch, ...detail },
        exitCode: null,
        signal: null,
        forced: false,
        hostLifetimeId: null,
        childLaunchId: null,
      },
    ]);
  }

  it.each(["operation", "profile", "generation", "request"])(
    "classifies a pending %s mismatch without retaining peer values",
    async (mismatch) => {
      const f = await connected();
      const edit = failure(
        f.client.request("task.registry.edit", {}, { operationId: "edit-221" }),
      );
      const concurrent = failure(f.client.request(read, {}));
      const { id } = f.asked("task.registry.edit")[0]!;
      f.child.stdout.write(
        frame({
          jsonrpc: "2.0",
          id,
          result: {
            status: "ok",
            data: {},
            requestId: mismatch === "request" ? "request-803" : id,
            operationId: mismatch === "operation" ? "edit-222" : "edit-221",
            context: {
              profileId: mismatch === "profile" ? "profile-913" : "profile",
              backendGeneration:
                mismatch === "generation" ? "backend-711" : "backend",
            },
          },
        }),
      );
      for (const error of await Promise.all([edit, concurrent]))
        expect(error).toMatchObject({
          state: "unknown",
          code: "crossed_response_context",
        });
      expectFailure(
        f.client,
        "pending",
        mismatch,
        mismatch === "operation"
          ? { activity: "task", operation: "different" }
          : {},
      );
    },
  );

  it.each([
    "poll first",
    "stop first",
    "missing",
    "unexpected",
    "other-pending",
  ])(
    "keeps the original poll and stop separate during Quit (%s)",
    async (order) => {
      const f = await connected();
      const poll = f.client.request(
        "chat.browser.next",
        { deadlineMillis: String(Date.now() + 14000) },
        { id: "poll-813" },
      );
      const stop = f.client.request(
        "computer.connector.stop",
        { kind: "quit" },
        { id: "stop-228", operationId: "effect-887" },
      );
      const read = f.asked("chat.browser.next")[0]!;
      const command = f.asked("computer.connector.stop")[0]!;
      expect(read.params).not.toHaveProperty("operationId");
      expect(command.params.operationId).toBe("effect-887");
      if (order === "poll first" || order === "stop first") {
        for (const original of order === "poll first"
          ? [read, command]
          : [command, read])
          f.reply(original);
        expect(await poll).toMatchObject({
          status: "ok",
          requestId: "poll-813",
        });
        expect(await poll).not.toHaveProperty("operationId");
        expect(await stop).toMatchObject({
          status: "ok",
          requestId: "stop-228",
          operationId: "effect-887",
        });
        expect(f.client.lifecycleObservations).toEqual([]);
      } else {
        const declined = Promise.all([failure(poll), failure(stop)]);
        const request = order === "missing" ? command : read;
        f.child.stdout.write(
          frame({
            jsonrpc: "2.0",
            id: request.id,
            result: {
              requestId: request.id,
              status: "ok",
              data: {},
              context: { profileId: "profile", backendGeneration: "backend" },
              ...(order === "missing"
                ? {}
                : {
                    operationId:
                      order === "other-pending"
                        ? command.params.operationId
                        : "stray-990",
                  }),
            },
          }),
        );
        for (const error of await declined)
          expect(error).toMatchObject({
            state: "unknown",
            code: "crossed_response_context",
          });
        expectFailure(f.client, "pending", "operation", {
          activity: order === "missing" ? "connection" : "browser-wait",
          operation: order,
        });
      }
      expect(f.sent).toHaveLength(2);
    },
  );

  it("distinguishes a browser response from a poll when an operation is omitted", async () => {
    const f = await connected();
    const waiting = failure(
      f.client.request("chat.browser.reply", {}, { operationId: "reply-370" }),
    );
    const request = f.asked("chat.browser.reply")[0]!;
    f.reply({ ...request, params: { body: {} } });
    expect(await waiting).toMatchObject({
      state: "unknown",
      code: "crossed_response_context",
    });
    expectFailure(f.client, "pending", "operation", {
      activity: "browser-response",
      operation: "missing",
    });
  });

  it("classifies a late wire fault without retaining the expired read or error details", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const late = vi.fn();
    const expired = failure(
      f.client.request(read, {}, { id: "read-512", late }),
    );
    await vi.advanceTimersByTimeAsync(2000);
    expect(await expired).toBeInstanceOf(ReadExpiredError);
    const concurrent = failure(f.client.request(read, {}));
    f.child.stdout.write(
      frame({
        jsonrpc: "2.0",
        id: f.asked(read)[0]!.id,
        error: {
          code: -32603,
          message: "private task details",
          data: { taskId: "task-723" },
        },
      }),
    );
    expect(await concurrent).toMatchObject({
      state: "unknown",
      code: "crossed_response_context",
    });
    expect(late).not.toHaveBeenCalled();
    expectFailure(f.client, "expired-call", "fault");
  });

  it("keeps a correlated refusal local to the pending read", async () => {
    const f = await connected();
    const refused = f.client.request(read, {});
    const concurrent = f.client.request(read, {});
    f.reply(
      f.asked(read)[0]!,
      {},
      { status: "unavailable", code: "registry_busy" },
    );
    f.reply(f.asked(read)[1]!);
    await expect(refused).resolves.toMatchObject({
      status: "unavailable",
      code: "registry_busy",
    });
    await expect(concurrent).resolves.toMatchObject({ status: "ok" });
    expect(f.client.lifecycleObservations).toEqual([]);
  });
});
