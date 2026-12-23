import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { inspect } from "node:util";
import { describe, expect, it, vi } from "vitest";

import { BridgeError, ReadExpiredError, type Client } from "../bridge/client";
import { TunnelBridge } from "../bridge/tunnel";
import type {
  ComputerTunnelDone,
  ComputerTunnelObservation,
  ComputerTunnelObserve,
  ComputerTunnelReport,
  ComputerTunnelState,
  Json,
} from "../bridge/wire";
import { PrivateConnectorKeyStore } from "./key";
import {
  ConnectorRuntimeEffectUnknown,
  SecureMcpConnectorRuntime,
  type ConnectorRuntimeLifecycleObservation,
} from "./remote";

// The desktop's side of the tunnel over the real bridge and a scripted client
// that plays Go's answers. No process, core, key or network takes part.

const context = { profileId: "p", backendGeneration: "g" };
const sha = (digit: string) => digit.repeat(64);

type Script = Readonly<{
  // What a submitted call answers: a job result, a refusal, or nothing.
  done?: Omit<ComputerTunnelDone, "job"> | "lost" | "never";
  refused?: string;
  state?: Partial<ComputerTunnelState>;
  // Holds back the answer that names the job.
  held?: Promise<void>;
  // Go asks for the yes first: the result waits for it.
  asks?: true;
  // Reports queued behind the result.
  behind?: ComputerTunnelReport[];
}>;

function core() {
  const scripts = new Map<string, Script[]>();
  const calls: { method: string; body: unknown }[] = [];
  const state: {
    -readonly [K in keyof ComputerTunnelState]: ComputerTunnelState[K];
  } = { running: false, unresolved: false, stops: "0", revision: "0" };
  // Reads whose answers the test delivers when it likes.
  let revision = 0;
  let delayed: Promise<void> | null = null;
  const queue: Pick<ComputerTunnelObservation, "done" | "report" | "admit">[] =
    [];
  const answers: Partial<ComputerTunnelObservation> = {};
  let number = 0;
  let alive = true;
  // Results that wait for the yes of their job.
  const awaiting = new Map<string, Script["done"]>();
  const hooks = { pause: () => {} };
  // Reads that the core has no room for.
  let busy = 0;
  // Whether the next read of the queue expires, and is answered late.
  let expiring = false;
  // Whether every read of the queue expires and is never answered.
  let silent = false;
  const client = {
    get verifiedContext() {
      if (!alive) throw new BridgeError("unavailable", "backend_unavailable");
      return context;
    },
    async request(
      method: string,
      body: Json,
      options: {
        id?: string;
        operationId?: string;
        late?: (outcome: unknown) => void;
      } = {},
    ) {
      calls.push({ method, body });
      if (!alive) throw new BridgeError("unknown", "backend_unavailable");
      const outcome = {
        requestId: options.id!,
        context,
        ...(options.operationId ? { operationId: options.operationId } : {}),
      };
      if (method === "computer.tunnel.observe" && busy > 0) {
        busy--;
        return {
          ...outcome,
          status: "refused" as const,
          code: "handler_backpressure",
        };
      }
      if (method === "computer.tunnel.observe") {
        const ask = body as unknown as ComputerTunnelObserve;
        const next = ask.next ? queue.shift() : undefined;
        const answer = {
          ...outcome,
          status: "ok" as const,
          data: {
            state: { ...state, revision: String(++revision) },
            ...next,
            ...(ask.ready === undefined
              ? {}
              : { ready: answers.ready, verdict: answers.verdict }),
            ...(ask.health ? { health: answers.health } : {}),
            ...(ask.polling ? { polling: answers.polling } : {}),
          } as unknown as Json,
        };
        if (silent && ask.next) throw new ReadExpiredError();
        if (expiring && ask.next) {
          expiring = false;
          setTimeout(() => options.late?.(answer), 0);
          throw new ReadExpiredError();
        }
        const wait = delayed;
        if (wait && !ask.next) {
          delayed = null;
          await wait;
        }
        return answer;
      }
      const name = method.slice("computer.tunnel.".length);
      // Go answers a withdraw with the job it was told of, and runs nothing.
      if (name === "withdraw")
        return { ...outcome, status: "ok" as const, data: body };
      if (name === "admit") {
        const answer = scripts.get(name)?.shift();
        if (answer?.refused)
          return {
            ...outcome,
            status: "refused" as const,
            code: answer.refused,
          };
        if (answer?.done === "lost") {
          alive = false;
          throw new BridgeError("unknown", "response_timeout");
        }
        const job = (body as { job: string }).job;
        const done = awaiting.get(job);
        if (done && typeof done === "object")
          queue.push({ done: { job, ...done } });
        return { ...outcome, status: "ok" as const, data: body };
      }
      const script = scripts.get(name)?.shift() ?? { done: { status: "ok" } };
      if (script.refused)
        return {
          ...outcome,
          status: "refused" as const,
          code: script.refused,
        };
      if (script.done === "lost") {
        alive = false;
        throw new BridgeError("unknown", "response_timeout");
      }
      const job = String(++number);
      // A stopped owner names no runtime and no exit.
      if (name === "stop") {
        delete state.runtimeGeneration;
        delete state.exit;
      }
      Object.assign(state, script.state);
      if (script.asks) {
        awaiting.set(job, script.done ?? { status: "ok" });
        queue.push({ admit: job });
      } else if (script.done !== "never")
        queue.push({ done: { job, ...script.done! } });
      for (const report of script.behind ?? []) queue.push({ report });
      await script.held;
      return { ...outcome, status: "ok" as const, data: { job } };
    },
  } as unknown as Client;
  const link = {
    tunnel: new TunnelBridge(client, async () => hooks.pause()),
    get backendAvailable() {
      return alive;
    },
  };
  return {
    link,
    calls,
    state,
    queue,
    answers,
    hooks,
    busy: (reads: number) => (busy = reads),
    expire: () => (expiring = true),
    silence: () => (silent = true),
    delay: (until: Promise<void>) => (delayed = until),
    on: (name: string, ...next: Script[]) => scripts.set(name, next),
    sent: (name: string) =>
      calls.filter((call) => call.method === `computer.tunnel.${name}`),
    kill: () => (alive = false),
  };
}

function runtime(
  host: ReturnType<typeof core>,
  observed: ConnectorRuntimeLifecycleObservation[] = [],
  recheckExecution?: () => Promise<void>,
) {
  return new SecureMcpConnectorRuntime(
    {
      root: "/private/connector",
      homePath: "/private/home",
      tempPath: "/private/tmp",
      ...(recheckExecution ? { recheckExecution } : {}),
    },
    {
      core: () => host.link,
      onLifecycleObservation: (observation) => observed.push(observation),
    },
  );
}

const configuration = {
  executablePath: "/app/tunnel-client",
  executableSha256: sha("a"),
  tunnelId: "tunnel_fixture",
  credentialReference: "file:/private/key",
  mcp: {
    electronPath: "/app/electron",
    entryPath: "/app/computer-mcp.cjs",
    launchContractPath: "/private/launch.json",
  },
};
const start = {
  executablePath: "/app/tunnel-client",
  executableSha256: sha("a"),
  connectorGeneration: 3,
  computerGeneration: 4,
  buildId: sha("b"),
  launchContractSha256: sha("c"),
};
const ready = {
  done: {
    status: "ok" as const,
    outcome: "ready" as const,
    runtimeGeneration: sha("d"),
    healthBaseUrl: "http://127.0.0.1:1",
  },
  state: { running: true, runtimeGeneration: sha("d") },
};
const stopped = {
  done: { status: "ok" as const },
  state: { running: false, stops: "1" },
};

describe("the desktop's side of Go's tunnel", () => {
  it("delivers each result, keeps the state and stops", async () => {
    const host = core();
    const tunnel = runtime(host);
    await tunnel.configure(configuration);
    await tunnel.doctor(configuration);
    host.on("start", ready);
    expect(await tunnel.start(start)).toEqual({
      state: "ready",
      runtimeGeneration: sha("d"),
      healthBaseUrl: "http://127.0.0.1:1",
    });
    expect(tunnel.isRunning()).toBe(true);
    expect(tunnel.hasUnresolvedEffect()).toBe(false);
    expect(tunnel.getTunnelObservation()).toBeNull();
    host.on("stop", stopped);
    await tunnel.stop();
    expect(tunnel.isRunning()).toBe(false);
    expect(host.sent("start")[0]!.body).toMatchObject({
      connectorGeneration: "3",
      computerGeneration: "4",
      stops: "0",
    });
    // A later start names the Stops the desktop has seen since.
    await tunnel.start(start).catch(() => undefined);
    expect(host.sent("start")[1]!.body).toMatchObject({ stops: "1" });
    await tunnel.stop();
  });

  it("makes no call to stop what was never asked for", async () => {
    const host = core();
    await runtime(host).stop();
    expect(host.calls).toEqual([]);
  });

  it("keeps a refusal and a failure apart from an unknown outcome", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.on(
      "configure",
      { done: { status: "refused", code: "CONNECTOR_ALREADY_RUNNING" } },
      { done: { status: "unknown" }, state: { unresolved: true } },
    );
    await expect(tunnel.configure(configuration)).rejects.toThrow(
      "CONNECTOR_ALREADY_RUNNING",
    );
    expect(tunnel.hasUnresolvedEffect()).toBe(false);
    await expect(tunnel.configure(configuration)).rejects.toBeInstanceOf(
      ConnectorRuntimeEffectUnknown,
    );
    expect(tunnel.hasUnresolvedEffect()).toBe(true);
  });

  for (const method of ["configure", "start", "stop"] as const)
    it(`never repeats a ${method} whose answer was lost`, async () => {
      const host = core();
      const tunnel = runtime(host);
      host.on(method, { done: "lost" });
      if (method === "stop") {
        host.on("start", ready);
        await tunnel.start(start);
        await expect(tunnel.stop()).rejects.toThrow(
          "CONNECTOR_STOP_UNCONFIRMED",
        );
      } else if (method === "configure") {
        await expect(tunnel.configure(configuration)).rejects.toBeInstanceOf(
          ConnectorRuntimeEffectUnknown,
        );
        await expect(tunnel.configure(configuration)).rejects.toBeInstanceOf(
          ConnectorRuntimeEffectUnknown,
        );
        await expect(tunnel.start(start)).rejects.toThrow(
          "CONNECTOR_CONFIGURE_OUTCOME_UNKNOWN",
        );
      } else {
        const first = await tunnel.start(start);
        expect(first.state).toBe("outcome_unknown");
        expect(await tunnel.start(start)).toBe(first);
        expect(tunnel.isRunning()).toBe(true);
      }
      expect(tunnel.hasUnresolvedEffect()).toBe(true);
      await expect(tunnel.stop()).rejects.toThrow("CONNECTOR_STOP_UNCONFIRMED");
      expect(host.sent(method)).toHaveLength(1);
    });

  it("leaves a start unknown when the core ends before its result", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.on("start", { done: "never" });
    const starting = tunnel.start(start);
    await vi.waitFor(() => expect(host.sent("start")).toHaveLength(1));
    host.kill();
    expect((await starting).state).toBe("outcome_unknown");
    expect(tunnel.hasUnresolvedEffect()).toBe(true);
  });

  it("asks again only what did not run", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.on("configure", { refused: "handler_backpressure" });
    await tunnel.configure(configuration);
    expect(host.sent("configure")).toHaveLength(2);
  });

  it("refuses without a core and sends nothing", async () => {
    const host = core();
    host.kill();
    const tunnel = runtime(host);
    await expect(tunnel.configure(configuration)).rejects.toThrow(
      "CONNECTOR_CONFIGURE_FAILED",
    );
    expect((await tunnel.start(start)).state).toBe("unreachable");
    expect(tunnel.hasUnresolvedEffect()).toBe(false);
    expect(await tunnel.observeTransport(sha("d"))).toEqual({
      healthy: false,
      verdict: "unknown",
    });
    expect(host.calls).toEqual([]);
  });

  it("does not confirm the stop of a tunnel whose core is gone", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.on("start", ready);
    await tunnel.start(start);
    host.kill();
    await expect(tunnel.stop()).rejects.toThrow("CONNECTOR_STOP_UNCONFIRMED");
    expect(tunnel.isRunning()).toBe(true);
  });

  it("ends the wait, not the ownership, when admission is withdrawn", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.on("start", { done: "never" });
    let closed = false;
    const starting = tunnel.start({
      ...start,
      beforeEffect: () => {
        if (closed) throw new Error("closed");
      },
    });
    await vi.waitFor(() => expect(host.sent("start")).toHaveLength(1));
    closed = true;
    await expect(starting).rejects.toThrow("closed");
    expect(tunnel.isRunning()).toBe(true);
    // Go is told which job is no longer admitted, once, and nothing is stopped.
    await vi.waitFor(() => expect(host.sent("withdraw")).toHaveLength(1));
    expect(host.sent("withdraw")[0]!.body).toEqual({ job: "1" });
    expect(host.sent("stop")).toEqual([]);
    host.on("stop", stopped);
    // The abandoned start's answer arrives withdrawn, as Go sends it.
    host.queue.push({
      done: {
        job: "1",
        status: "refused",
        code: "CONNECTOR_ADMISSION_WITHDRAWN",
      },
    });
    await tunnel.stop();
    await vi.waitFor(() => expect(tunnel.isRunning()).toBe(false));
  });

  it("withdraws a job that is named only after admission went", async () => {
    const host = core();
    const tunnel = runtime(host);
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    host.on("start", { done: "never", held });
    let closed = false;
    const starting = tunnel.start({
      ...start,
      beforeEffect: () => {
        if (closed) throw new Error("closed");
      },
    });
    await vi.waitFor(() => expect(host.sent("start")).toHaveLength(1));
    closed = true;
    await expect(starting).rejects.toThrow("closed");
    expect(host.sent("withdraw")).toEqual([]);
    release();
    await vi.waitFor(() => expect(host.sent("withdraw")).toHaveLength(1));
    expect(host.sent("withdraw")[0]!.body).toEqual({ job: "1" });
    host.queue.push({ done: { job: "1", status: "ok" } });
  });

  it("withdraws a configuration and still waits for what Go says", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.on("configure", { done: "never" });
    let closed = false;
    let settled = false;
    const configuring = tunnel
      .configure({
        ...configuration,
        beforeEffect: () => {
          if (closed) throw new Error("closed");
        },
      })
      .finally(() => (settled = true));
    const refused = expect(configuring).rejects.toThrow(
      "CONNECTOR_ADMISSION_WITHDRAWN",
    );
    await vi.waitFor(() => expect(host.sent("configure")).toHaveLength(1));
    closed = true;
    await vi.waitFor(() => expect(host.sent("withdraw")).toHaveLength(1));
    expect(host.sent("withdraw")[0]!.body).toEqual({ job: "1" });
    // The write may have run, so only Go's answer ends the wait.
    expect(settled).toBe(false);
    host.queue.push({
      done: {
        job: "1",
        status: "refused",
        code: "CONNECTOR_ADMISSION_WITHDRAWN",
      },
    });
    await refused;
  });

  it("withdraws nothing for a call that already ended", async () => {
    const host = core();
    const tunnel = runtime(host);
    let closed = false;
    const beforeEffect = () => {
      if (closed) throw new Error("closed");
    };
    await tunnel.configure({ ...configuration, beforeEffect });
    host.on("start", ready);
    await tunnel.start({ ...start, beforeEffect });
    closed = true;
    await new Promise((resolve) => setTimeout(resolve, 150));
    expect(host.sent("withdraw")).toEqual([]);
  });

  // The caller's admission: each question is recorded among the calls.
  function admission(host: ReturnType<typeof core>) {
    const caller = {
      closed: false,
      beforeEffect: () => {
        host.calls.push({ method: "beforeEffect", body: null });
        if (caller.closed) throw new Error("closed");
      },
    };
    return caller;
  }

  it("says yes only when Go asks, right after asking the caller", async () => {
    const host = core();
    const tunnel = runtime(host);
    const caller = admission(host);
    host.on("configure", { asks: true });
    await tunnel.configure({ ...configuration, ...caller });
    host.on("start", { ...ready, asks: true });
    expect((await tunnel.start({ ...start, ...caller })).state).toBe("ready");
    const sent = host.calls.map((call) => call.method);
    for (const method of ["configure", "start", "admit"])
      for (const [at, name] of sent.entries())
        if (name === `computer.tunnel.${method}`)
          expect(sent[at - 1]).toBe("beforeEffect");
    expect(host.sent("admit")).toHaveLength(2);
  });

  it.each(["configure", "start"] as const)(
    "sends no second %s once admission went in the pause",
    async (effect) => {
      const host = core();
      const tunnel = runtime(host);
      const caller = admission(host);
      host.on(effect, { refused: "handler_backpressure" });
      host.hooks.pause = () => (caller.closed = true);
      await expect(
        effect === "start"
          ? tunnel.start({ ...start, ...caller })
          : tunnel.configure({ ...configuration, ...caller }),
      ).rejects.toThrow(/closed|CONNECTOR_ADMISSION_WITHDRAWN/u);
      expect(host.sent(effect)).toHaveLength(1);
      expect(host.sent("admit")).toEqual([]);
    },
  );

  it("sends no second yes once admission went in the pause", async () => {
    const host = core();
    const tunnel = runtime(host);
    const caller = admission(host);
    host.on("start", { ...ready, asks: true });
    host.on("admit", { refused: "handler_backpressure" });
    host.hooks.pause = () => (caller.closed = true);
    await expect(tunnel.start({ ...start, ...caller })).rejects.toThrow(
      "closed",
    );
    await vi.waitFor(() => expect(host.sent("withdraw")).toHaveLength(1));
    expect(host.sent("admit")).toHaveLength(1);
    host.queue.push({ done: { job: "1", status: "refused" } });
  });

  it("says no yes to a job named after admission went", async () => {
    const host = core();
    const tunnel = runtime(host);
    const caller = admission(host);
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    host.on("start", { ...ready, asks: true, held });
    const starting = tunnel.start({ ...start, ...caller });
    await vi.waitFor(() => expect(host.sent("start")).toHaveLength(1));
    caller.closed = true;
    await expect(starting).rejects.toThrow("closed");
    release();
    await vi.waitFor(() => expect(host.sent("withdraw")).toHaveLength(1));
    expect(host.sent("admit")).toEqual([]);
    host.queue.push({ done: { job: "1", status: "refused" } });
  });

  it("answers a question that came before the answer naming its job", async () => {
    const host = core();
    const tunnel = runtime(host);
    // A running tunnel is watched, so the question is taken at once.
    host.on("start", ready);
    await tunnel.start(start);
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    host.on("configure", { asks: true, held });
    const configuring = tunnel.configure(configuration);
    await vi.waitFor(() => expect(host.queue).toEqual([]));
    expect(host.sent("admit")).toEqual([]);
    release();
    await configuring;
    expect(host.sent("admit")).toHaveLength(1);
    host.on("stop", stopped);
    await tunnel.stop();
  });

  it("keeps a yes whose answer was lost unknown", async () => {
    const configured = core();
    configured.on("configure", { asks: true });
    configured.on("admit", { done: "lost" });
    const first = runtime(configured);
    await expect(first.configure(configuration)).rejects.toBeInstanceOf(
      ConnectorRuntimeEffectUnknown,
    );
    expect(first.hasUnresolvedEffect()).toBe(true);
    const started = core();
    started.on("start", { ...ready, asks: true });
    started.on("admit", { done: "lost" });
    const second = runtime(started);
    const result = await second.start(start);
    expect(result.state).toBe("outcome_unknown");
    expect(await second.start(start)).toEqual(result);
    expect(started.sent("start")).toHaveLength(1);
  });

  // A resource recheck that the test holds, once it says so.
  function recheck() {
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    const gate = {
      hold: false,
      release: () => release(),
      run: () => (gate.hold ? held : Promise.resolve()),
    };
    return gate;
  }

  it.each([
    ["configure", false],
    ["configure", true],
    ["start", false],
    ["start", true],
  ] as const)(
    "refuses a %s from before a Stop, core bound: %s",
    async (effect, bound) => {
      const host = core();
      const gate = recheck();
      const tunnel = runtime(host, [], gate.run);
      if (bound) await tunnel.doctor(configuration);
      gate.hold = true;
      const asked =
        effect === "start"
          ? tunnel.start(start)
          : tunnel.configure(configuration);
      const refused = expect(asked).rejects.toThrow(
        "CONNECTOR_ADMISSION_WITHDRAWN",
      );
      await tunnel.stop();
      gate.release();
      await refused;
      expect(host.sent(effect)).toEqual([]);
    },
  );

  it("sends the count of Stops it knew when the start was asked", async () => {
    const host = core();
    const gate = recheck();
    const tunnel = runtime(host, [], gate.run);
    await tunnel.doctor(configuration);
    gate.hold = true;
    const starting = tunnel.start(start);
    // Go counts a Stop that this runtime was not asked for, and a read says so.
    host.state.stops = "1";
    Object.assign(host.answers, { ready: false, verdict: "unreachable" });
    expect((await tunnel.observeTransport(sha("d")))?.verdict).toBe(
      "unreachable",
    );
    gate.release();
    await starting.catch(() => undefined);
    expect(host.sent("start")[0]!.body).toMatchObject({ stops: "0" });
  });

  it("says no yes after a Stop, and leaves the answer to Go", async () => {
    const host = core();
    const tunnel = runtime(host);
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    host.on("start", { ...ready, asks: true, held });
    let settled = false;
    const starting = tunnel.start(start).finally(() => (settled = true));
    const refused = expect(starting).rejects.toThrow(
      "CONNECTOR_ADMISSION_WITHDRAWN",
    );
    await vi.waitFor(() => expect(host.sent("start")).toHaveLength(1));
    host.on("stop", stopped);
    const stopping = tunnel.stop();
    release();
    await vi.waitFor(() => expect(host.sent("withdraw")).toHaveLength(1));
    expect(host.sent("admit")).toEqual([]);
    expect(settled).toBe(false);
    host.queue.push({
      done: {
        job: "1",
        status: "refused",
        code: "CONNECTOR_ADMISSION_WITHDRAWN",
      },
    });
    await refused;
    await stopping;
  });

  it.each(["delivered", "lost"])(
    "keeps a Stop with a %s unknown end final",
    async (how) => {
      const host = core();
      const tunnel = runtime(host);
      host.on("start", ready);
      await tunnel.start(start);
      host.on("stop", {
        done:
          how === "lost"
            ? "lost"
            : { status: "unknown", code: "CONNECTOR_STOP_UNCONFIRMED" },
      });
      await expect(tunnel.stop()).rejects.toThrow("CONNECTOR_STOP_UNCONFIRMED");
      expect(tunnel.hasUnresolvedEffect()).toBe(true);
      const sent = host.calls.length;
      await expect(tunnel.stop()).rejects.toThrow("CONNECTOR_STOP_UNCONFIRMED");
      await expect(tunnel.start(start)).rejects.toThrow(
        "CONNECTOR_STOP_UNCONFIRMED",
      );
      await expect(tunnel.configure(configuration)).rejects.toBeInstanceOf(
        ConnectorRuntimeEffectUnknown,
      );
      expect(host.calls).toHaveLength(sent);
    },
  );

  it.each([
    ["no room in the core", 4, null],
    ["room on a later try", 2, { healthy: true, verdict: "healthy" }],
  ] as const)("samples the transport with %s", async (_name, busy, answer) => {
    vi.useFakeTimers();
    try {
      const host = core();
      const tunnel = runtime(host);
      await tunnel.doctor(configuration);
      Object.assign(host.answers, { ready: true, verdict: "healthy" });
      host.busy(busy);
      let settled = false;
      const sample = tunnel
        .observeTransport(sha("d"))
        .finally(() => (settled = true));
      // A pause may be set only after the timers so far have run.
      while (!settled) await vi.advanceTimersByTimeAsync(1_000);
      expect(await sample).toEqual(answer);
    } finally {
      vi.useRealTimers();
    }
  });

  it("takes what is still queued behind the last result", async () => {
    const host = core();
    const observed: ConnectorRuntimeLifecycleObservation[] = [];
    const tunnel = runtime(host, observed);
    const report: ComputerTunnelReport = {
      source: "connector-anchor",
      event: "close",
      code: "CONNECTOR_ANCHOR_CLOSE",
      state: "observed",
      phase: "closing",
      runtimeGeneration: sha("d"),
      signal: "SIGKILL",
      forced: true,
    };
    host.on("start", ready);
    await tunnel.start(start);
    host.on("stop", {
      ...stopped,
      behind: [report, { ...report, event: "cleanup-unknown" }],
    });
    await tunnel.stop();
    await vi.waitFor(() => expect(observed).toHaveLength(2));
    expect(host.queue).toEqual([]);
  });

  it("keeps watching after an expired read and takes its late answer", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.expire();
    await tunnel.configure(configuration);
    expect(host.sent("observe").length).toBeGreaterThan(1);
  });

  it("gives up on a core that answers no read, and never starts twice", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.silence();
    host.on("start", ready);
    const first = await tunnel.start(start);
    expect(first.state).toBe("outcome_unknown");
    expect(host.sent("observe")).toHaveLength(6);
    expect(await tunnel.start(start)).toBe(first);
    expect(host.sent("start")).toHaveLength(1);
  });

  it("keeps the newer state when an older read is answered after a Stop", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.on("start", ready);
    await tunnel.start(start);
    Object.assign(host.answers, { ready: true, verdict: "healthy" });
    let release!: () => void;
    host.delay(new Promise<void>((resolve) => (release = resolve)));
    // Read while the tunnel runs, answered only after the Stop ended it.
    const early = tunnel.observeTransport(sha("d"));
    host.on("stop", stopped);
    await tunnel.stop();
    await vi.waitFor(() => expect(tunnel.isRunning()).toBe(false));
    // No later read can put a wrong state right.
    host.busy(50);
    release();
    await early;
    expect(tunnel.isRunning()).toBe(false);
  });

  it("observes an exit, its report and what Go judges", async () => {
    const host = core();
    const observed: ConnectorRuntimeLifecycleObservation[] = [];
    const tunnel = runtime(host, observed);
    host.on("start", ready);
    await tunnel.start(start);
    const report: ComputerTunnelReport = {
      source: "connector-tunnel",
      event: "exit",
      code: "CONNECTOR_TUNNEL_EXIT",
      state: "observed",
      phase: "active",
      runtimeGeneration: sha("d"),
      exitCode: 0,
      forced: false,
    };
    host.state.exit = { exited: true, code: 0 };
    host.queue.push({ report });
    await vi.waitFor(() =>
      expect(observed).toEqual([{ ...report, signal: null }]),
    );
    expect(tunnel.getTunnelObservation()).toEqual({
      state: "exited",
      runtimeGeneration: sha("d"),
    });
    expect(tunnel.isRunning()).toBe(true);
    Object.assign(host.answers, { ready: false, verdict: "exited" });
    expect(await tunnel.observeTransport(sha("d"))).toEqual({
      healthy: false,
      verdict: "exited",
    });
    expect(await tunnel.checkHealth()).toBe(false);
    host.on("stop", stopped);
    await tunnel.stop();
  });

  it("reads health and polling only of a running tunnel", async () => {
    const host = core();
    const tunnel = runtime(host);
    expect(await tunnel.observeHealth()).toBeNull();
    expect(await tunnel.observePolling()).toBeNull();
    host.on("start", ready);
    await tunnel.start(start);
    Object.assign(host.answers, {
      health: { runtimeGeneration: sha("d"), expectedInstanceId: "i" },
      polling: { runtimeGeneration: sha("d"), samples: { cycles: "1" } },
    });
    expect(await tunnel.observeHealth()).toEqual(host.answers.health);
    expect(await tunnel.observePolling()).toEqual(host.answers.polling);
    host.on("stop", stopped);
    await tunnel.stop();
  });

  it("announces a stop before it, and takes a failed one back", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.on("start", ready);
    await tunnel.start(start);
    const announced = () =>
      host
        .sent("observe")
        .map((call) => (call.body as ComputerTunnelObserve).closing)
        .filter((closing) => closing !== undefined);
    await expect(
      tunnel.observeStopAttempt(async () => {
        expect(announced()).toEqual([true]);
        throw new Error("drain failed");
      }),
    ).rejects.toThrow("drain failed");
    expect(announced()).toEqual([true, false]);
    host.on("stop", stopped);
    await tunnel.observeStopAttempt(() => tunnel.stop());
    expect(announced()).toEqual([true, false, true]);
  });

  it("asks Go about a picked file", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.on(
      "probe",
      {
        done: {
          status: "ok",
          canonicalPath: "/app/tunnel-client",
          sha256: sha("a"),
          version: "1.2.3",
        },
      },
      { done: { status: "ok" } },
      {
        done: {
          status: "refused",
          code: "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE",
        },
      },
    );
    expect(
      await tunnel.probe({ executablePath: "/app/tunnel-client" }),
    ).toEqual({
      executablePath: "/app/tunnel-client",
      executableSha256: sha("a"),
      version: "1.2.3",
      protocol: "openai-tunnel-client/v1",
    });
    const selection = {
      executablePath: "/app/tunnel-client",
      executableSha256: sha("a"),
    };
    await tunnel.verify(selection);
    await expect(tunnel.verify(selection)).rejects.toThrow(
      "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE",
    );
    expect(host.sent("probe")[1]!.body).toMatchObject({ verifyOnly: true });
  });

  it("never carries, logs or throws the key", async () => {
    const root = await fs.realpath(
      await fs.mkdtemp(path.join(os.tmpdir(), "farol-tunnel-key-")),
    );
    const key = ["fixture", "never", "disclosed"].join("-");
    const logged: unknown[] = [];
    const spies = (["log", "info", "warn", "error"] as const).map((level) =>
      vi
        .spyOn(console, level)
        .mockImplementation((...line: unknown[]) => logged.push(line)),
    );
    try {
      const store = new PrivateConnectorKeyStore({ root });
      await store.store(key);
      const credentialReference = await store.reference();
      const host = core();
      const tunnel = runtime(host);
      const thrown: unknown[] = [];
      host.on(
        "configure",
        { done: { status: "failed", code: "CONNECTOR_CONFIGURE_FAILED" } },
        { done: "lost" },
      );
      for (let attempt = 0; attempt < 2; attempt++)
        await tunnel
          .configure({ ...configuration, credentialReference })
          .catch((error: unknown) => thrown.push(error));
      expect(thrown).toHaveLength(2);
      expect(host.sent("configure")[0]!.body).toMatchObject({
        credentialReference,
      });
      expect(
        inspect([host.calls, thrown, logged], { depth: null }),
      ).not.toContain(key);
    } finally {
      for (const spy of spies) spy.mockRestore();
      await fs.rm(root, { recursive: true, force: true });
    }
  });
});
