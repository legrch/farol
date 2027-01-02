import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Client } from "../../apps/desktop/engine/bridge/client.ts";
import {
  BridgeError,
  RequestNotSentError,
} from "../../apps/desktop/engine/bridge/errors.ts";
import { SettingsDocuments } from "../../apps/desktop/engine/bridge/computer/settings.ts";
import {
  Decoder,
  frame,
} from "../../apps/desktop/engine/bridge/channel/frame.ts";
import {
  validate,
  maxFrameBytes,
  type TaskHandoffMutation,
  type Outcome,
  type Json,
  type Request,
  protocolMajor,
  protocolMinor,
} from "../../apps/desktop/engine/bridge/wire.ts";

// Real desktop Client and frame codec against a framed in-memory peer, with fake
// time. Task methods stand for any effect that carries an absolute host budget.
// The peer models a retained ACK; it is not Go journal or provider proof.
const scope = { profileId: "profile", backendGeneration: "backend" };
const taskId = "t-0123456789abcdef01234567";
const projectId = "selected-project";
const revision = "a".repeat(40);
const dispatchId = "original-create";
const receipt = {
  state: "known",
  code: "",
  reference: { threadId: "thread@provider", turnId: "turn-1" },
  lifecycle: "running",
  result: "",
  cancelRequested: false,
} as const;
function payload(request: Request): Json {
  const operationId =
    request.params.operationId ??
    (request.params.body as { operationId?: string }).operationId;
  return { operationId: operationId!, taskId, receipt } as unknown as Json;
}
const readBody = { operationId: dispatchId };
function read(client: Client, options: Parameters<Client["request"]>[2] = {}) {
  return client.request("task.handoff.operation", readBody, options);
}
// The body of an effect of one handed off task.
function effectBody(method: string, deadlineMillis: string) {
  return method === "create"
    ? { deadlineMillis, projectId, expectedRevision: revision, message: "once" }
    : { deadlineMillis, taskId, dispatchId, message: "once" };
}
// The budget an effect caller passes: 29 s for Go, 30 s for the transport.
function effect(
  client: Client,
  method = "create",
  operationId = dispatchId,
  id = "original-effect",
) {
  const invokedAt = Date.now();
  return client.request(
    `task.handoff.${method}`,
    effectBody(method, String(invokedAt + 29000)),
    {
      id,
      operationId,
      timeoutMs: 30000,
      deadlineAtMillis: invokedAt + 30000,
    },
  );
}

async function transportFixture() {
  const child = Object.assign(new EventEmitter(), {
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
  });
  const sent: Request[] = [];
  const reply = (
    request: Request,
    status: Outcome["status"] = "ok",
    data: Json = payload(request),
  ) => {
    child.stdout.write(
      frame({
        jsonrpc: "2.0",
        id: request.id,
        result: {
          status,
          requestId: request.id,
          context: scope,
          ...(request.params.operationId === undefined
            ? {}
            : { operationId: request.params.operationId }),
          ...(status === "unknown" ? { code: "TASK_OUTCOME_UNKNOWN" } : {}),
          data,
        },
      }),
    );
  };
  const decoder = new Decoder();
  child.stdin.on("data", (bytes: Buffer) => {
    decoder.push(bytes, (value) => {
      expect(validate("Request", value)).toBe(true);
      const request = value as Request;
      sent.push(request);
      if (request.method === "core.handshake") {
        reply(request, "ok", {
          protocolMajor,
          protocolMinor,
          buildId: "controlled-build",
          ...scope,
          capabilities: [],
          maxFrameBytes,
        });
      }
    });
  });
  const client = new Client(child as unknown as ChildProcessWithoutNullStreams);
  await client.handshake(
    {
      protocolMajor,
      protocolMinor,
      buildId: "controlled-build",
      profileId: scope.profileId,
    },
    1000,
  );
  return {
    client,
    sent,
    reply,
    close: async () => {
      await client.close();
      child.stdin.destroy();
      child.stdout.destroy();
      child.stderr.destroy();
    },
  };
}

describe("desktop Client host deadlines (controlled transport)", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(1760000000000);
  });
  afterEach(() => {
    vi.clearAllTimers();
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  // A timely ACK fits the original 30 s transport/29 s Go budget. Go separately
  // verifies queue, execution and settlement using that exact wire timestamp.
  it.each(["create", "continue", "message"] as const)(
    "accepts a valid original %s ACK at 17 seconds without stopping shared observation",
    async (method) => {
      const f = await transportFixture();
      try {
        const operationId = `deadline-${method}`;
        const pending = effect(f.client, method, operationId);
        const settled = pending.then(
          (data) => ({ data }),
          (error: unknown) => ({ error }),
        );
        const original = f.sent.at(-1)!;
        expect(original.params.operationId).toBe(operationId);
        expect(original.params.body).toMatchObject(
          effectBody(method, "1760000029000"),
        );
        setTimeout(() => f.reply(original), 17000);
        await vi.advanceTimersByTimeAsync(2000);
        const observation = f.client.request(
          "task.handoff.operation",
          { operationId },
          { timeoutMs: 16000 },
        );
        const shared = f.sent.at(-1)!;
        const observed = observation.then(
          (data) => ({ data }),
          (error: unknown) => ({ error }),
        );
        await vi.advanceTimersByTimeAsync(15000);
        expect(await settled).toMatchObject({
          data: { status: "ok", data: { operationId, taskId, receipt } },
        });
        f.reply(shared);
        expect(await observed).toMatchObject({
          data: { data: { operationId, taskId } },
        });
        expect(f.sent.map((request) => request.method)).toEqual([
          "core.handshake",
          `task.handoff.${method}`,
          "task.handoff.operation",
        ]);
      } finally {
        await f.close();
      }
    },
  );

  it("expires at the original transport deadline even when Client framing consumes time", async () => {
    const f = await transportFixture();
    let settled = false;
    try {
      const stringify = JSON.stringify;
      let frames = 0;
      vi.spyOn(JSON, "stringify").mockImplementation((value) => {
        if (value?.method === "task.handoff.create" && ++frames === 1)
          vi.advanceTimersByTime(5000);
        return stringify(value);
      });
      const pending = effect(f.client);
      const outcome = pending.then(
        (value) => {
          settled = true;
          return value;
        },
        (error: unknown) => {
          settled = true;
          return error;
        },
      );
      expect(Date.now()).toBe(1760000005000);
      await vi.advanceTimersByTimeAsync(25000);
      // This assertion is the required absolute transport deadline, not a new
      // relative wait after the Client's own framing work.
      expect(settled).toBe(true);
      expect(await outcome).toMatchObject({
        state: "unknown",
        code: "response_timeout",
      });
      expect(() => f.client.verifiedContext).toThrow(BridgeError);
      expect(
        f.sent.filter((request) => request.method === "task.handoff.create"),
      ).toHaveLength(1);
    } finally {
      await vi.advanceTimersByTimeAsync(30000);
      await f.close();
    }
  });

  it("refuses an expired Task before write with a concrete not-sent error and preserves the Client and original unsent ID", async () => {
    const f = await transportFixture();
    try {
      const stringify = JSON.stringify;
      let frames = 0;
      let original: Request | undefined;
      const delayed = vi
        .spyOn(JSON, "stringify")
        .mockImplementation((value) => {
          if (value?.method === "task.handoff.create" && ++frames === 1) {
            original = value as Request;
            vi.advanceTimersByTime(30000);
          }
          return stringify(value);
        });
      const failure = await effect(f.client).catch((error: unknown) => error);
      delayed.mockRestore();
      expect(failure).toBeInstanceOf(RequestNotSentError);
      expect(failure).toMatchObject({
        state: "refused",
        code: "request_deadline_expired",
      });
      expect(original!.params.operationId).toBe(dispatchId);
      expect(original!.params.body).toHaveProperty(
        "deadlineMillis",
        "1760000029000",
      );
      expect(f.sent.map((request) => request.method)).toEqual([
        "core.handshake",
      ]);
      expect(f.client.verifiedContext).toEqual(scope);
      expect(vi.getTimerCount()).toBe(0);
      // The next explicit read carries the unsent frame's wire sequence,
      // proving that Client did not consume it.
      const next = read(f.client, { id: "after-unsent" });
      expect(f.sent.at(-1)!.id).toBe(original!.id);
      f.reply(f.sent.at(-1)!);
      await expect(next).resolves.toMatchObject({ requestId: "after-unsent" });
      expect(f.sent.map((request) => request.method)).toEqual([
        "core.handshake",
        "task.handoff.operation",
      ]);
    } finally {
      await f.close();
    }
  });

  it("keeps an existing shared read usable when absolute expiry occurs during another Client frame", async () => {
    const f = await transportFixture();
    try {
      const observed = read(f.client, { timeoutMs: 16000 });
      const shared = f.sent.at(-1)!;
      const stringify = JSON.stringify;
      const delayed = vi
        .spyOn(JSON, "stringify")
        .mockImplementation((value) => {
          if (value?.method === "task.handoff.create")
            vi.advanceTimersByTime(5000);
          return stringify(value);
        });
      const failure = await f.client
        .request("task.handoff.create", effectBody("create", "1760000029000"), {
          id: "unsent-original",
          operationId: dispatchId,
          timeoutMs: 30000,
          deadlineAtMillis: 1760000002000,
        })
        .catch((error: unknown) => error);
      delayed.mockRestore();
      expect(failure).toBeInstanceOf(RequestNotSentError);
      expect(failure).toMatchObject({
        state: "refused",
        code: "request_deadline_expired",
      });
      expect(f.sent.map((request) => request.method)).toEqual([
        "core.handshake",
        "task.handoff.operation",
      ]);
      expect(vi.getTimerCount()).toBe(1);
      f.reply(shared);
      await expect(observed).resolves.toHaveProperty(
        "data.operationId",
        dispatchId,
      );
      expect(f.client.verifiedContext).toEqual(scope);
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      await f.close();
    }
  });

  it.each([
    NaN,
    Infinity,
    -Infinity,
    1.5,
    Number.MAX_SAFE_INTEGER + 1,
    "1760000001000",
    null,
  ])(
    "refuses malformed absolute host deadline %s without writing or consuming its ID",
    async (deadlineAtMillis) => {
      const f = await transportFixture();
      try {
        const body = { operationId: dispatchId };
        await expect(
          f.client.request("task.handoff.operation", body, {
            id: "original-read",
            deadlineAtMillis: deadlineAtMillis as number,
          }),
        ).rejects.toMatchObject({ state: "refused", code: "invalid_deadline" });
        expect(f.sent.map((request) => request.method)).toEqual([
          "core.handshake",
        ]);
        const pending = f.client.request("task.handoff.operation", body, {
          id: "original-read",
        });
        f.reply(f.sent.at(-1)!);
        await expect(pending).resolves.toMatchObject({
          requestId: "original-read",
        });
        expect(f.client.verifiedContext).toEqual(scope);
      } finally {
        await f.close();
      }
    },
  );

  it.each([
    { timeoutMs: 1000, deadlineOffset: 20000, expiresAfter: 16000 },
    { timeoutMs: 10000, deadlineOffset: 1000, expiresAfter: 1000 },
    { timeoutMs: undefined, deadlineOffset: undefined, expiresAfter: 17000 },
  ])(
    "gives an effect the time of a save on top, up to its absolute deadline ($expiresAfter ms)",
    async ({ timeoutMs, deadlineOffset, expiresAfter }) => {
      const f = await transportFixture();
      try {
        const pending = f.client.request(
          "task.handoff.create",
          effectBody("create", "1760000029000"),
          {
            id: "original-effect",
            operationId: dispatchId,
            ...(timeoutMs === undefined ? {} : { timeoutMs }),
            ...(deadlineOffset === undefined
              ? {}
              : { deadlineAtMillis: Date.now() + deadlineOffset }),
          },
        );
        let settled = false;
        const failure = pending.catch((error: unknown) => {
          settled = true;
          return error;
        });
        await vi.advanceTimersByTimeAsync(expiresAfter - 1);
        expect(settled).toBe(false);
        await vi.advanceTimersByTimeAsync(1);
        expect(await failure).toMatchObject({
          state: "unknown",
          code: "response_timeout",
        });
        expect(f.sent.at(-1)!.params).not.toHaveProperty("deadlineAtMillis");
        expect(f.sent.at(-1)!.params.body).not.toHaveProperty(
          "deadlineAtMillis",
        );
        expect(() => f.client.verifiedContext).toThrow(BridgeError);
      } finally {
        await f.close();
      }
    },
  );

  it("keeps the existing relative transport cap with an absolute host deadline", async () => {
    const f = await transportFixture();
    try {
      await expect(
        f.client.request(
          "task.handoff.operation",
          { operationId: dispatchId },
          { timeoutMs: 30001, deadlineAtMillis: Date.now() + 1000 },
        ),
      ).rejects.toMatchObject({ state: "refused", code: "invalid_deadline" });
      expect(f.sent.map((request) => request.method)).toEqual([
        "core.handshake",
      ]);
      expect(f.client.verifiedContext).toEqual(scope);
    } finally {
      await f.close();
    }
  });

  it("starts the relative timer after framing when the absolute option is omitted", async () => {
    const f = await transportFixture();
    try {
      const stringify = JSON.stringify;
      let frames = 0;
      vi.spyOn(JSON, "stringify").mockImplementation((value) => {
        if (value?.method === "task.handoff.catalogue" && ++frames === 1)
          vi.advanceTimersByTime(5000);
        return stringify(value);
      });
      const pending = f.client.request(
        "task.handoff.catalogue",
        {},
        { timeoutMs: 16000 },
      );
      let settled = false;
      const failure = pending.catch((error: unknown) => {
        settled = true;
        return error;
      });
      expect(Date.now()).toBe(1760000005000);
      await vi.advanceTimersByTimeAsync(15999);
      expect(settled).toBe(false);
      await vi.advanceTimersByTimeAsync(1);
      expect(await failure).toMatchObject({
        state: "unknown",
        code: "response_timeout",
      });
    } finally {
      await f.close();
    }
  });

  it.each([
    ["TaskHandoffCreate", "create"],
    ["TaskHandoffFollow", "continue"],
    ["TaskHandoffStop", "stop"],
  ])("requires a closed decimal deadline on %s", (shape, method) => {
    const deadlineMillis = "1760000029000";
    const body =
      method === "stop"
        ? { deadlineMillis, taskId, dispatchId }
        : effectBody(method, deadlineMillis);
    expect(validate(shape, body)).toBe(true);
    for (const value of [
      undefined,
      null,
      1760000029000,
      "",
      "01",
      "-1",
      "1.5",
      "NaN",
      "Infinity",
    ])
      expect(validate(shape, { ...body, deadlineMillis: value })).toBe(false);
    expect(validate(shape, { ...body, timeoutMs: 30000 })).toBe(false);
    expect(
      validate("TaskHandoffStatusRequest", {
        taskId,
        deadlineMillis: "1760000029000",
      }),
    ).toBe(false);
  });

  it("retains the final transport acknowledgement reserve after a Go reply at 29 seconds", async () => {
    const f = await transportFixture();
    try {
      const pending = effect(f.client);
      const original = f.sent.at(-1)!;
      let settled = false;
      void pending.then(() => {
        settled = true;
      });
      await vi.advanceTimersByTimeAsync(29000);
      expect(settled).toBe(false);
      f.reply(original);
      await expect(pending).resolves.toMatchObject({
        status: "ok",
        data: { operationId: dispatchId, taskId },
      });
      expect(f.client.verifiedContext).toEqual(scope);
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      await f.close();
    }
  });

  it("keeps a missing ACK unknown, stops pending shared observation and never replays", async () => {
    const f = await transportFixture();
    try {
      const pending = effect(f.client);
      const original = f.sent.at(-1)!;
      const effectError = expect(pending).rejects.toMatchObject({
        state: "unknown",
        code: "response_timeout",
      });
      await vi.advanceTimersByTimeAsync(1000);
      // Start the shared read later, with a deadline beyond every permitted
      // effect wait (Client caps those at 30 seconds). Its rejection must come
      // from the effect stopping the shared Client, not its own read timer.
      const observation = f.client.request(
        "task.handoff.operation",
        { operationId: dispatchId },
        { timeoutMs: 30000 },
      );
      const observationError = expect(observation).rejects.toMatchObject({
        state: "unknown",
        code: "response_timeout",
      });
      await vi.advanceTimersByTimeAsync(29000);
      await effectError;
      await observationError;
      // A late valid ACK is not new authority and cannot reopen this Client.
      f.reply(original);
      await expect(
        effect(f.client, "create", dispatchId, "again"),
      ).rejects.toMatchObject({
        state: "unavailable",
        code: "backend_unavailable",
      });
      expect(f.sent.map((request) => request.method)).toEqual([
        "core.handshake",
        "task.handoff.create",
        "task.handoff.operation",
      ]);
      expect(original.params.operationId).toBe(dispatchId);
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      await f.close();
    }
  });

  it("delivers a lost provider ACK as unknown with its partial lineage and sends only the explicit read", async () => {
    const f = await transportFixture();
    try {
      const pending = effect(f.client);
      const original = f.sent.at(-1)!;
      const data: TaskHandoffMutation = {
        taskId,
        dispatchId,
        accepted: false,
        receipt: {
          state: "outcome_unknown",
          code: "CODEX_TASK_OUTCOME_UNKNOWN",
          reference: { threadId: "original-partial-thread" },
          result: "",
          cancelRequested: false,
        },
      };
      setTimeout(
        () => f.reply(original, "unknown", data as unknown as Json),
        15000,
      );
      await vi.advanceTimersByTimeAsync(15000);
      await expect(pending).resolves.toMatchObject({
        status: "unknown",
        code: "TASK_OUTCOME_UNKNOWN",
        data,
      });
      const observation = read(f.client);
      expect(f.sent.at(-1)!.params).not.toHaveProperty("operationId");
      f.reply(f.sent.at(-1)!);
      await expect(observation).resolves.toMatchObject({ status: "ok" });
      expect(f.sent.map((request) => request.method)).toEqual([
        "core.handshake",
        "task.handoff.create",
        "task.handoff.operation",
      ]);
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      await f.close();
    }
  });
});

// Go reads the folders of one command for up to 20 s and answers the wait for
// the next document at a deadline one second short of the desktop's own. A call
// over the document that outlives its time must not take the core with it.
describe("a call over the settings document that outlives its time", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(1760000000000);
  });
  afterEach(() => {
    vi.clearAllTimers();
    vi.restoreAllMocks();
    vi.useRealTimers();
  });
  const state = (sequence: string) =>
    ({
      sequence,
      document: "e30=",
      served: "none",
      assessment: {
        buildId: "build",
        runtimeCurrent: false,
        confirmed: false,
        connectorUncertain: false,
        folders: [],
        taskReady: false,
        holds: {
          ordinary: false,
          recovering: false,
          checking: false,
          chat: false,
        },
      },
    }) as unknown as Json;

  it("is lost alone: the core serves the next call", async () => {
    const f = await transportFixture();
    try {
      const documents = new SettingsDocuments(f.client, () => {});
      const search = documents.ask(
        "computer.folder.guide.observe",
        { operationId: "00000000-0000-4000-8000-000000000001" },
        { body: "FolderObserveGuideRequest", answer: "FolderGuideAnswer" },
        { effect: false, timeoutMs: 16000 },
      );
      const original = f.sent.at(-1)!;
      await vi.advanceTimersByTimeAsync(20000);
      await expect(search).resolves.toEqual({ status: "unknown" });
      f.reply(original, "ok", {});
      const after = read(f.client);
      f.reply(f.sent.at(-1)!);
      await expect(after).resolves.toMatchObject({ status: "ok" });
    } finally {
      await f.close();
    }
  });

  it("waits on after a wait Go answered late, and shows what it brought", async () => {
    const f = await transportFixture();
    try {
      const served: string[] = [];
      let announced = 0;
      const documents = new SettingsDocuments(f.client, (item) =>
        served.push(item.sequence),
      );
      documents.follow(
        () => {},
        () => (announced += 1),
      );
      const original = f.sent.at(-1)!;
      expect(original.method).toBe("computer.settings.document.next");
      await vi.advanceTimersByTimeAsync(16000);
      expect(documents.state).toBe("running");
      const second = f.sent.at(-1)!;
      expect(second).not.toBe(original);
      f.reply(original, "ok", state("2"));
      await vi.advanceTimersByTimeAsync(0);
      expect(served).toEqual(["2"]);
      expect(announced).toBe(1);
      const after = read(f.client);
      f.reply(f.sent.at(-1)!);
      await expect(after).resolves.toMatchObject({ status: "ok" });
    } finally {
      await f.close();
    }
  });
});
