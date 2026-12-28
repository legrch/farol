import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import { afterEach, describe, expect, it, vi } from "vitest";
import { changeAuthority, holdAuthority, type Held } from "./authority.ts";
import { Client } from "../client.ts";
import {
  BridgeError,
  ReadExpiredError,
  RequestNotSentError,
} from "../errors.ts";
import { Decoder, frame } from "../frame.ts";
import { SettingsDocuments } from "./settings.ts";
import type {
  Context,
  Json,
  Outcome,
  Request,
  SettingsDocumentState,
} from "../wire.ts";

const peer: Context = { profileId: "profile", backendGeneration: "backend" };
const state = (sequence: string): SettingsDocumentState => ({
  sequence,
  document: JSON.stringify({ revision: Number(sequence) }),
  served: "none",
});
const body = {
  command: '{"kind":"computer.rename","name":"a"}',
  change: { kind: "rename", now: "2026-12-23T10:00:00.000Z", input: "{}" },
};

/** Each call takes the next scripted answer; one too many fails the test. */
function harness(...script: ((options: Asked) => unknown)[]) {
  const calls: { method: string; body: Json }[] = [];
  const served: string[] = [];
  const client = {
    verifiedContext: peer,
    request: (async (method: string, sent: Json, options: Asked) => {
      calls.push({ method, body: sent });
      return script.shift()!(options);
    }) as unknown as Client["request"],
  };
  const link = new SettingsDocuments(client, (item) =>
    served.push(item.sequence),
  );
  return { link, calls, served };
}
type Asked = {
  id: string;
  operationId: string;
  late?: (outcome: Outcome) => void;
};
const outcome = (options: Asked, rest: object): Outcome =>
  ({
    status: "ok",
    requestId: options.id,
    operationId: options.operationId,
    context: peer,
    ...rest,
  }) as Outcome;
const answers = (data: object) => (options: Asked) =>
  outcome(options, { data: data as Json });
const refuses = (code: string) => (options: Asked) =>
  outcome(options, { status: "refused", code });
// Every handler of the core was taken.
const crowded = (options: Asked) =>
  outcome(options, { status: "unavailable", code: "handler_backpressure" });
const fails = (error: unknown) => () => {
  throw error;
};
// No hold of these tests is granted too late.
const lapsed = () => {
  throw new Error("lapsed");
};
const changed = (rest: object = {}) => ({
  status: "done",
  stopped: false,
  recorded: false,
  state: state("4"),
  ...rest,
});

const evidence = {
  version: "0.153.4",
  protocol: "codex-app-server/v2",
  executableSha256: "a".repeat(64),
  schemaSha256: "b".repeat(64),
  capabilities: {
    dynamicTools: true,
    correlatedToolCalls: true,
    descendantObservation: true,
    collabObservation: true,
    compaction: true,
  },
};

afterEach(() => vi.useRealTimers());

describe("a change of the authority on the pipe", () => {
  it("is unknown where a finished check of a Codex says nothing", async () => {
    for (const [codex, status] of [
      [undefined, "unknown"],
      [{}, "unknown"],
      [{ code: "CODEX_HOST_PROBE_FAILED", evidence }, "unknown"],
      [{ code: "CODEX_HOST_PROBE_FAILED" }, "done"],
      [{ evidence }, "done"],
    ] as const) {
      const h = harness(answers(changed(codex ? { codex } : {})));
      const reply = await changeAuthority(h.link, {
        command: '{"kind":"host.verify-codex"}',
        codex: {},
      });
      expect(reply.status).toBe(status);
      expect(h.calls).toHaveLength(1);
    }
    const h = harness(answers(changed({ status: "refused", code: "X" })));
    await expect(
      changeAuthority(h.link, {
        command: '{"kind":"host.verify-codex"}',
        codex: {},
      }),
    ).resolves.toMatchObject({ status: "refused", code: "X" });
  });

  it("is asked once and shows the document it answers", async () => {
    const h = harness(answers(changed()));
    const reply = await changeAuthority(h.link, body);
    expect(reply).toMatchObject({ status: "done", answer: changed() });
    expect(h.calls).toEqual([{ method: "computer.authority.change", body }]);
    expect(h.served).toEqual(["4"]);
  });

  // The real client in front of a core that answers this late.
  const core = async (after: number) => {
    const child = Object.assign(new EventEmitter(), {
      pid: 123,
      exitCode: null,
      signalCode: null,
      stdin: new PassThrough(),
      stdout: new PassThrough(),
      stderr: new PassThrough(),
      kill: vi.fn(() => true),
    });
    const decoder = new Decoder();
    child.stdin.on("data", (bytes: Buffer) =>
      decoder.push(bytes, (value) => {
        const { id, method, params } = value as Request;
        const { operationId } = params;
        const hello = method === "core.handshake";
        const data = hello
          ? {
              protocolMajor: 1,
              protocolMinor: 0,
              buildId: "build",
              ...peer,
              capabilities: [],
              maxFrameBytes: 1048576,
            }
          : changed(
              method && "codex" in (params.body as object)
                ? { codex: { evidence } }
                : {},
            );
        const result = { status: "ok", requestId: id, context: peer, data };
        const answered = { ...result, ...(operationId ? { operationId } : {}) };
        const say = () =>
          child.stdout.write(frame({ jsonrpc: "2.0", id, result: answered }));
        if (hello) say();
        else setTimeout(say, after);
      }),
    );
    const client = new Client(
      child as unknown as ChildProcessWithoutNullStreams,
      true,
    );
    const hello = { protocolMajor: 1, protocolMinor: 0, buildId: "build" };
    await client.handshake({ ...hello, profileId: "profile" }, 1000);
    return new SettingsDocuments(client, () => undefined);
  };

  it.each([
    ["a change that has a Codex checked", { codex: {} }, 74_000, "done"],
    ["one nobody answers", { codex: {} }, 76_000, "unknown"],
    ["any other change", { change: body.change }, 29_000, "done"],
    ["any other change, no longer", { change: body.change }, 31_000, "unknown"],
  ])("waits its own time for %s", async (_, effect, after, status) => {
    const link = await core(after);
    vi.useFakeTimers();
    const asked = changeAuthority(link, { command: body.command, ...effect });
    await vi.advanceTimersByTimeAsync(80_000);
    await expect(asked).resolves.toMatchObject({ status });
  });

  it.each(["refused", "unknown"] as const)(
    "keeps Go's own answer apart: %s",
    async (status) => {
      const h = harness(
        answers(changed({ status, code: "AUTHORITY_CHANGE_IN_PROGRESS" })),
      );
      await expect(changeAuthority(h.link, body)).resolves.toMatchObject({
        status,
        code: "AUTHORITY_CHANGE_IN_PROGRESS",
      });
      expect(h.calls).toHaveLength(1);
    },
  );

  it.each([
    ["a lost answer", fails(new BridgeError("unknown", "backend_exited"))],
    [
      "an operation Go has already seen",
      refuses("computer_authority_repeated"),
    ],
    ["an answer of another shape", answers({ status: "done" })],
    ["one that did not answer in time", fails(new ReadExpiredError())],
  ])(
    "never reads %s as a refusal, and asks no second time",
    async (_, script) => {
      const h = harness(script);
      const reply = await changeAuthority(h.link, body);
      expect(reply.status).toBe("unknown");
      expect(h.calls).toHaveLength(1);
    },
  );

  it("refuses what provably never ran, without a second call", async () => {
    for (const script of [fails(new RequestNotSentError()), crowded]) {
      const h = harness(script);
      const reply = await changeAuthority(h.link, body);
      expect(reply).toMatchObject({ status: "refused", unrun: true });
      expect(h.calls).toHaveLength(1);
    }
    await expect(changeAuthority(null, body)).resolves.toMatchObject({
      status: "refused",
      code: "SETTINGS_UNAVAILABLE",
      unrun: true,
    });
  });

  it("still shows the settings of an answer that came too late", async () => {
    let late: ((value: Outcome) => void) | undefined;
    let asked: Asked | undefined;
    const h = harness((options) => {
      asked = options;
      late = options.late;
      throw new ReadExpiredError();
    });
    await changeAuthority(h.link, body);
    expect(h.served).toEqual([]);
    late!(outcome(asked!, { data: changed() as unknown as Json }));
    expect(h.served).toEqual(["4"]);
    expect(h.calls).toHaveLength(1);
  });
});

describe("a hold of the authority on the pipe", () => {
  const granted = { status: "done", id: "hold-1", state: state("4") };
  const freed = answers({ status: "done", state: state("4") });

  it("is released once", async () => {
    const h = harness(answers(granted), freed);
    const held = await holdAuthority(h.link, "update", lapsed);
    if (!held.held) throw new Error("not held");
    await Promise.all([held.release(), held.release()]);
    expect(h.calls).toEqual([
      { method: "computer.authority.hold", body: { kind: "update" } },
      { method: "computer.authority.release", body: { id: "hold-1" } },
    ]);
  });

  it("carries what Go says of the tasks handed off", async () => {
    const h = harness(answers({ ...granted, handedOff: "unknown" }));
    await expect(
      holdAuthority(h.link, "update", lapsed),
    ).resolves.toMatchObject({ held: true, handedOff: "unknown" });
  });

  it("says who holds it where Go refused", async () => {
    const h = harness(
      answers({
        status: "refused",
        code: "AUTHORITY_CHANGE_IN_PROGRESS",
        heldBy: "authority-change",
        running: "computer.rename",
        state: state("4"),
      }),
    );
    await expect(holdAuthority(h.link, "update", lapsed)).resolves.toEqual({
      held: false,
      status: "refused",
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
      heldBy: "authority-change",
      running: "computer.rename",
    });
  });

  it("is not held after a lost answer or without a core", async () => {
    const h = harness(fails(new BridgeError("unknown", "backend_exited")));
    await expect(
      holdAuthority(h.link, "update", lapsed),
    ).resolves.toMatchObject({
      held: false,
      status: "unknown",
    });
    expect(h.calls).toHaveLength(1);
    await expect(holdAuthority(null, "update", lapsed)).resolves.toMatchObject({
      held: false,
      status: "refused",
    });
  });

  // The caller was told it holds nothing, so only what it gave for this ends
  // the hold.
  it("hands a hold granted too late to its caller to end", async () => {
    let late: ((value: Outcome) => void) | undefined;
    let asked: Asked | undefined;
    const h = harness((options) => {
      asked = options;
      late = options.late;
      throw new ReadExpiredError();
    }, freed);
    const lapsed = vi.fn((release: Held["release"]) => void release());
    await expect(
      holdAuthority(h.link, "update", lapsed),
    ).resolves.toMatchObject({ held: false, status: "unknown" });
    expect(lapsed).not.toHaveBeenCalled();
    late!(outcome(asked!, { data: granted as unknown as Json }));
    await Promise.resolve();
    expect(h.calls.at(-1)).toEqual({
      method: "computer.authority.release",
      body: { id: "hold-1" },
    });
    expect(h.calls).toHaveLength(2);
  });

  it("asks a release again only while it provably never ran", async () => {
    vi.useFakeTimers();
    const h = harness(answers(granted), crowded, freed);
    const held = await holdAuthority(h.link, "update", lapsed);
    if (!held.held) throw new Error("not held");
    const ended = held.release();
    await vi.runAllTimersAsync();
    await ended;
    expect(h.calls).toHaveLength(3);

    const lost = harness(
      answers(granted),
      fails(new BridgeError("unknown", "timed_out")),
    );
    const other = await holdAuthority(lost.link, "update", lapsed);
    if (!other.held) throw new Error("not held");
    await other.release();
    expect(lost.calls).toHaveLength(2);
  });
});
