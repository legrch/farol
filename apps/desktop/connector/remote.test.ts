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
import {
  SecureMcpConnectorRuntime,
  type ConnectorRuntimeLifecycleObservation,
} from "./remote";

// What the desktop reads of Go's tunnel, over the real bridge and a scripted
// client that plays Go's answers. No process, core, key or network takes part.

const context = { profileId: "p", backendGeneration: "g" };
const sha = (digit: string) => digit.repeat(64);

type Script = Readonly<{
  // What a submitted call answers: a job result, a refusal, or nothing.
  done?: Omit<ComputerTunnelDone, "job"> | "lost" | "never";
  refused?: string;
  state?: Partial<ComputerTunnelState>;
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
  const queue: Pick<ComputerTunnelObservation, "done" | "report">[] = [];
  const answers: Partial<ComputerTunnelObservation> = {};
  let number = 0;
  let alive = true;
  // What Go's owner of the starts and stops shows.
  let shown: { running: boolean; unresolved: boolean } | undefined;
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
      if (script.done !== "never")
        queue.push({ done: { job, ...script.done! } });
      for (const report of script.behind ?? []) queue.push({ report });
      return { ...outcome, status: "ok" as const, data: { job } };
    },
  } as unknown as Client;
  const link = {
    tunnel: new TunnelBridge(client, async () => hooks.pause()),
    connection: {
      get seen() {
        return shown as never;
      },
      // Go's next word: a stopped tunnel is shown no longer.
      read: async () => {
        if (!state.running) shown = undefined;
        return shown as never;
      },
    },
    get backendAvailable() {
      return alive;
    },
  };
  return {
    link,
    // Go shows a tunnel running, as its own start left it.
    run: () => {
      Object.assign(state, { running: true, runtimeGeneration: sha("d") });
      shown = {
        running: true,
        unresolved: false,
        runtimeGeneration: sha("d"),
      } as never;
    },
    show: (next: typeof shown) => (shown = next),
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
) {
  return new SecureMcpConnectorRuntime(
    {
      root: "/private/connector",
      homePath: "/private/home",
      tempPath: "/private/tmp",
    },
    {
      core: () => host.link,
      onLifecycleObservation: (observation) => observed.push(observation),
    },
  );
}

const stopped = {
  done: { status: "ok" as const },
  state: { running: false, stops: "1" },
};

describe("what the desktop reads of Go's tunnel", () => {
  it("stops the tunnel Go shows running, though it asked for none", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.run();
    expect(tunnel.isRunning()).toBe(true);
    expect(tunnel.hasUnresolvedEffect()).toBe(false);
    host.on("stop", stopped);
    await tunnel.stop();
    expect(tunnel.isRunning()).toBe(false);
    expect(host.sent("stop")).toHaveLength(1);
  });

  it("makes no call to stop where nothing was asked and nothing shows", async () => {
    const host = core();
    await runtime(host).stop();
    expect(host.calls).toEqual([]);
  });

  it("asks for a stop while Go is still starting", async () => {
    const host = core();
    host.show({ running: false, unresolved: false, starting: true } as never);
    host.on("stop", stopped);
    await runtime(host).stop();
    expect(host.sent("stop")).toHaveLength(1);
  });

  it("is unresolved where Go says so", () => {
    const host = core();
    const tunnel = runtime(host);
    host.show({ running: false, unresolved: true });
    expect(tunnel.hasUnresolvedEffect()).toBe(true);
  });

  it("keeps a failed stop apart from an unknown one", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.run();
    host.on(
      "stop",
      { done: { status: "refused" }, state: { running: true } },
      { done: { status: "unknown" }, state: { running: true } },
    );
    await expect(tunnel.stop()).rejects.toThrow("CONNECTOR_STOP_UNCONFIRMED");
    expect(tunnel.hasUnresolvedEffect()).toBe(false);
    await expect(tunnel.stop()).rejects.toThrow("CONNECTOR_STOP_UNCONFIRMED");
    expect(tunnel.hasUnresolvedEffect()).toBe(true);
  });

  it.each(["delivered", "lost"])(
    "keeps a Stop with a %s unknown end final",
    async (how) => {
      const host = core();
      const tunnel = runtime(host);
      host.run();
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
      expect(host.calls).toHaveLength(sent);
    },
  );

  it("asks again only what did not run", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.run();
    host.on("stop", { refused: "handler_backpressure" }, stopped);
    await tunnel.stop();
    expect(host.sent("stop")).toHaveLength(2);
  });

  it("refuses without a core and sends nothing", async () => {
    const host = core();
    host.kill();
    const tunnel = runtime(host);
    await expect(
      tunnel.probe({ executablePath: "/app/tunnel-client" }),
    ).rejects.toThrow("TUNNEL_CLIENT_PROBE_FAILED");
    expect(await tunnel.observeTransport(sha("d"))).toEqual({
      healthy: false,
      verdict: "unknown",
    });
    expect(host.calls).toEqual([]);
  });

  it("does not confirm the stop of a tunnel whose core is gone", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.run();
    host.kill();
    await expect(tunnel.stop()).rejects.toThrow("CONNECTOR_STOP_UNCONFIRMED");
    expect(tunnel.isRunning()).toBe(true);
  });

  it.each([
    ["no room in the core", 4, null],
    ["room on a later try", 2, { healthy: true, verdict: "healthy" }],
  ] as const)("samples the transport with %s", async (_name, busy, answer) => {
    vi.useFakeTimers();
    try {
      const host = core();
      const tunnel = runtime(host);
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
    host.run();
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
    host.run();
    host.expire();
    host.on("stop", stopped);
    await tunnel.stop();
    expect(host.sent("observe").length).toBeGreaterThan(1);
  });

  it("gives up on a core that answers no read, and never stops twice", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.run();
    host.silence();
    host.on("stop", stopped);
    await expect(tunnel.stop()).rejects.toThrow("CONNECTOR_STOP_UNCONFIRMED");
    expect(host.sent("observe")).toHaveLength(6);
    await expect(tunnel.stop()).rejects.toThrow("CONNECTOR_STOP_UNCONFIRMED");
    expect(host.sent("stop")).toHaveLength(1);
  });

  it("keeps the newer state when an older read is answered after a Stop", async () => {
    const host = core();
    const tunnel = runtime(host);
    // Without an owner's state the tunnel's own says what runs.
    Object.assign(host.state, { running: true, runtimeGeneration: sha("d") });
    Object.assign(host.answers, { ready: true, verdict: "healthy" });
    await tunnel.observeTransport(sha("d"));
    expect(tunnel.isRunning()).toBe(true);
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
    host.run();
    Object.assign(host.answers, { ready: true, verdict: "healthy" });
    // A read of a running tunnel starts the watch over its queue.
    await tunnel.observeTransport(sha("d"));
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
    expect(await tunnel.checkHealth()).toBe(false);
    host.run();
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
    host.run();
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
});
