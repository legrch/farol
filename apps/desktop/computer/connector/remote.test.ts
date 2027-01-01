import { describe, expect, it, vi } from "vitest";

import type { Client } from "../../engine/bridge/client";
import { BridgeError, ReadExpiredError } from "../../engine/bridge/errors";
import { TunnelBridge } from "../../engine/bridge/computer/tunnel";
import type {
  ComputerTunnelDone,
  ComputerTunnelObservation,
  ComputerTunnelObserve,
  ComputerTunnelReport,
  ComputerTunnelState,
  Json,
} from "../../engine/bridge/wire";
import {
  SecureMcpConnectorRuntime,
  type ConnectorRuntimeLifecycleObservation,
} from "./remote";

// What the desktop reads of Go's tunnel, over the real bridge and a scripted
// client that plays Go's answers. No process, core, key or network takes part.

const context = { profileId: "p", backendGeneration: "g" };
const sha = (digit: string) => digit.repeat(64);
const polled = { runtimeGeneration: sha("d"), samples: { cycles: "1" } };
const healthy = { ready: true, verdict: "healthy", polling: polled } as const;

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
  // What Go answers a health check with, where it is not healthy.
  let refusal: { status: "refused" | "unavailable"; code: string } | undefined;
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
      if (
        method === "computer.tunnel.observe" &&
        refusal &&
        (body as ComputerTunnelObserve).ready !== undefined
      )
        return { ...outcome, ...refusal };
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
    // Go stopped it: a stopped owner names no runtime and no exit.
    end: () => {
      delete state.runtimeGeneration;
      delete state.exit;
      Object.assign(state, { running: false, stops: "1" });
      shown = undefined;
    },
    show: (next: typeof shown) => (shown = next),
    calls,
    state,
    queue,
    answers,
    hooks,
    busy: (reads: number) => (busy = reads),
    refuse: (status: "refused" | "unavailable", code: string) =>
      (refusal = { status, code }),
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

const picked = { executablePath: "/app/tunnel-client" };
const answered = {
  done: {
    status: "ok" as const,
    canonicalPath: "/app/tunnel-client",
    sha256: sha("a"),
    version: "1.0.0",
  },
};

describe("what the desktop reads of Go's tunnel", () => {
  it("shows the tunnel that Go shows, and asks nothing for it", () => {
    const host = core();
    const tunnel = runtime(host);
    expect(tunnel.isRunning()).toBe(false);
    host.run();
    expect(tunnel.isRunning()).toBe(true);
    expect(tunnel.hasUnresolvedEffect()).toBe(false);
    host.end();
    expect(tunnel.isRunning()).toBe(false);
    expect(host.calls).toEqual([]);
  });

  it("is unresolved where Go says so", () => {
    const host = core();
    const tunnel = runtime(host);
    host.show({ running: false, unresolved: true });
    expect(tunnel.hasUnresolvedEffect()).toBe(true);
  });

  it("asks again only what did not run", async () => {
    const host = core();
    host.on("probe", { refused: "handler_backpressure" }, answered);
    await runtime(host).probe(picked);
    expect(host.sent("probe")).toHaveLength(2);
  });

  it("refuses without a core and sends nothing", async () => {
    const host = core();
    host.kill();
    const tunnel = runtime(host);
    await expect(
      tunnel.probe({ executablePath: "/app/tunnel-client" }),
    ).rejects.toThrow("TUNNEL_CLIENT_PROBE_FAILED");
    expect(await tunnel.check(sha("d"))).toEqual({ healthy: false });
    expect(host.calls).toEqual([]);
  });

  it.each([
    ["no room in the core", 4, { healthy: null }],
    ["room on a later try", 2, { healthy: true, polling: polled }],
  ] as const)("checks the health with %s", async (_name, busy, answer) => {
    vi.useFakeTimers();
    try {
      const host = core();
      const tunnel = runtime(host);
      Object.assign(host.answers, healthy);
      host.busy(busy);
      let settled = false;
      const sample = tunnel.check(sha("d")).finally(() => (settled = true));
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
    host.on("probe", {
      ...answered,
      behind: [report, { ...report, event: "cleanup-unknown" }],
    });
    await tunnel.probe(picked);
    await vi.waitFor(() => expect(observed).toHaveLength(2));
    expect(host.queue).toEqual([]);
  });

  it("keeps watching after an expired read and takes its late answer", async () => {
    const host = core();
    const tunnel = runtime(host);
    host.expire();
    host.on("probe", answered);
    await tunnel.probe(picked);
    expect(host.sent("observe").length).toBeGreaterThan(1);
  });

  it("gives up on a core that answers no read, and asks it once", async () => {
    const host = core();
    host.silence();
    host.on("probe", answered);
    await expect(runtime(host).probe(picked)).rejects.toThrow(
      "TUNNEL_CLIENT_PROBE_FAILED",
    );
    expect(host.sent("observe")).toHaveLength(6);
    expect(host.sent("probe")).toHaveLength(1);
  });

  it("keeps the newer state when an older read is answered after a Stop", async () => {
    const host = core();
    const tunnel = runtime(host);
    // Without an owner's state the tunnel's own says what runs.
    Object.assign(host.state, { running: true, runtimeGeneration: sha("d") });
    Object.assign(host.answers, healthy);
    await tunnel.check(sha("d"));
    expect(tunnel.isRunning()).toBe(true);
    let release!: () => void;
    host.delay(new Promise<void>((resolve) => (release = resolve)));
    // Read while the tunnel runs, answered only after the Stop ended it.
    const early = tunnel.check(sha("d"));
    host.end();
    await vi.waitFor(() => expect(tunnel.isRunning()).toBe(false));
    // No later read can put a wrong state right.
    host.busy(50);
    release();
    await early;
    expect(tunnel.isRunning()).toBe(false);
  });

  it("shows nothing of an ended core, and running only by its successor", async () => {
    const old = core();
    const next = core();
    let current = old;
    const tunnel = new SecureMcpConnectorRuntime(
      { root: "/r", homePath: "/h", tempPath: "/t" },
      { core: () => current.link },
    );
    old.run();
    Object.assign(old.answers, healthy);
    await tunnel.check(sha("d"));
    expect(tunnel.isRunning()).toBe(true);
    let release!: () => void;
    old.delay(new Promise<void>((resolve) => (release = resolve)));
    const sample = tunnel.check(sha("d"));
    old.kill();
    // The host has not yet put the successor in the old core's place.
    tunnel.reset(old.link);
    expect(tunnel.isRunning()).toBe(false);
    expect(tunnel.hasUnresolvedEffect()).toBe(false);
    release();
    await sample;
    expect(tunnel.isRunning()).toBe(false);
    current = next;
    expect(tunnel.isRunning()).toBe(false);
    next.run();
    expect(tunnel.isRunning()).toBe(true);
  });

  it("says what it last knew of a core that is gone, and not as running", () => {
    const host = core();
    const tunnel = runtime(host);
    host.run();
    expect(tunnel.lastKnown()).toEqual({
      current: true,
      running: true,
      unresolved: false,
    });
    host.kill();
    expect(tunnel.lastKnown()).toEqual({
      current: false,
      wasRunning: true,
      unresolved: false,
    });
    // The host saw its child end: what it knew of the tunnel stays on record.
    tunnel.reset(host.link);
    expect(tunnel.lastKnown()).toEqual({
      current: false,
      wasRunning: true,
      unresolved: false,
    });
  });

  it("is current again only when the successor has shown its tunnel", () => {
    const old = core();
    const next = core();
    let current = old;
    const tunnel = new SecureMcpConnectorRuntime(
      { root: "/r", homePath: "/h", tempPath: "/t" },
      { core: () => current.link },
    );
    old.run();
    old.kill();
    tunnel.reset(old.link);
    current = next;
    const past = { current: false, wasRunning: true, unresolved: false };
    expect(tunnel.lastKnown()).toEqual(past);
    next.show({ running: false, unresolved: false });
    expect(tunnel.lastKnown()).toEqual({
      current: true,
      running: false,
      unresolved: false,
    });
  });

  it("knows nothing of a tunnel no core ever showed", () => {
    const host = core();
    host.kill();
    expect(runtime(host).lastKnown()).toBeNull();
  });

  it("ends the call an ended core never answered and serves the next", async () => {
    const old = core();
    const next = core();
    let current = old;
    const tunnel = new SecureMcpConnectorRuntime(
      { root: "/r", homePath: "/h", tempPath: "/t" },
      { core: () => current.link },
    );
    old.on("probe", { done: "never" });
    const lost = expect(tunnel.probe(picked)).rejects.toThrow(
      "TUNNEL_CLIENT_PROBE_FAILED",
    );
    await vi.waitFor(() =>
      expect(old.sent("observe").length).toBeGreaterThan(0),
    );
    old.kill();
    tunnel.reset(old.link);
    await lost;
    current = next;
    next.on("probe", answered);
    await expect(tunnel.probe(picked)).resolves.toMatchObject({
      version: "1.0.0",
    });
    expect(next.sent("probe")).toHaveLength(1);
    expect(old.sent("probe")).toHaveLength(1);
  });

  it("observes an exit, its report and what Go judges", async () => {
    const host = core();
    const observed: ConnectorRuntimeLifecycleObservation[] = [];
    const tunnel = runtime(host, observed);
    host.run();
    Object.assign(host.answers, healthy);
    // A read of a running tunnel starts the watch over its queue.
    await tunnel.check(sha("d"));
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
    host.refuse("unavailable", "CONNECTOR_TUNNEL_EXITED");
    expect(await tunnel.check(sha("d"))).toEqual({
      healthy: false,
      code: "CONNECTOR_TUNNEL_EXITED",
    });
    host.end();
  });

  it("passes on why Go took no check as no evidence", async () => {
    const host = core();
    host.refuse("refused", "CONNECTOR_APP_VERIFICATION_NOT_READY");
    expect(await runtime(host).check("")).toEqual({
      healthy: null,
      code: "CONNECTOR_APP_VERIFICATION_NOT_READY",
    });
    // One read, with both asked at once, whatever the answer was.
    expect(host.sent("observe").map((call) => call.body)).toEqual([
      { ready: "", polling: true },
    ]);
  });

  it("reads an answer without its counters as a check that failed", async () => {
    const host = core();
    Object.assign(host.answers, { ready: true });
    expect(await runtime(host).check(sha("d"))).toEqual({
      healthy: false,
      code: "tunnel_response_invalid",
    });
  });

  it("reads health only of a running tunnel", async () => {
    const host = core();
    const tunnel = runtime(host);
    expect(await tunnel.observeHealth()).toBeNull();
    host.run();
    Object.assign(host.answers, {
      health: { runtimeGeneration: sha("d"), expectedInstanceId: "i" },
    });
    expect(await tunnel.observeHealth()).toEqual(host.answers.health);
    host.end();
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
    await expect(
      tunnel.probe({
        executablePath: "/app/tunnel-client",
        expectedDiscovery: {
          canonicalPath: "/app/tunnel-client",
          sha256: sha("a"),
        },
      }),
    ).rejects.toThrow("TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE");
    expect(host.sent("probe")[1]!.body).toMatchObject({
      expectedPath: "/app/tunnel-client",
      expectedSha256: sha("a"),
    });
  });
});
