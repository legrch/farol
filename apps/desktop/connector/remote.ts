import { createHash, randomUUID } from "node:crypto";
import {
  BridgeError,
  ReadExpiredError,
  RequestNotSentError,
} from "../bridge/client.ts";
import type {
  Admission,
  TunnelBridge,
  TunnelSubmission,
} from "../bridge/tunnel.ts";
import type {
  ComputerConnectorHealthSnapshot,
  ComputerConnectorPollingSamples,
  ComputerTunnelDone,
  ComputerTunnelObservation,
  ComputerTunnelObserve,
  ComputerTunnelReport,
  ComputerTunnelState,
} from "../bridge/wire.ts";

// The desktop's side of the one tunnel client. Go alone configures, checks,
// starts, watches and stops it. This holds what Go last said, so that the
// callers that must answer at once can, and what Go cannot know: that an answer
// was lost on the way. A lost answer to configure, start or stop is unknown, is
// never asked again, and stays unknown for the life of this process.

export type ConnectorRuntimeLifecycleObservation = Readonly<{
  source: ComputerTunnelReport["source"];
  event:
    | "exit"
    | "close"
    | "error"
    | "disconnect"
    | "invalid-receipt"
    | "cleanup-unknown";
  code:
    | "CONNECTOR_TUNNEL_EXIT"
    | "CONNECTOR_TUNNEL_ERROR"
    | "CONNECTOR_TUNNEL_RECEIPT_INVALID"
    | "CONNECTOR_ANCHOR_EXIT"
    | "CONNECTOR_ANCHOR_CLOSE"
    | "CONNECTOR_ANCHOR_ERROR"
    | "CONNECTOR_IPC_DISCONNECTED"
    | "CONNECTOR_STOP_UNCONFIRMED";
  state: ComputerTunnelReport["state"];
  phase: ComputerTunnelReport["phase"];
  runtimeGeneration: string;
  exitCode: number | null;
  signal: NodeJS.Signals | null;
  forced: boolean;
}>;

export type ConnectorStartResult = Readonly<
  | {
      state: "ready";
      runtimeGeneration: string;
      healthBaseUrl: string;
    }
  | {
      state: "unreachable" | "outcome_unknown";
      runtimeGeneration: string;
      code: string;
    }
>;

export type TunnelClientProbe = Readonly<{
  executablePath: string;
  executableSha256: string;
  version: string;
  protocol: "openai-tunnel-client/v1";
}>;

export class ConnectorRuntimeEffectUnknown extends Error {}

/** The Go core, as far as the tunnel needs it. */
export type TunnelLink = Readonly<{
  tunnel: Pick<
    TunnelBridge,
    | "configure"
    | "doctor"
    | "start"
    | "stop"
    | "probe"
    | "observe"
    | "admit"
    | "withdraw"
  >;
  backendAvailable: boolean;
}>;

type Options = Readonly<{
  root: string;
  homePath: string;
  tempPath: string;
  recheckExecution?: () => Promise<void>;
}>;

type Dependencies = Readonly<{
  core: () => TunnelLink | null;
  onLifecycleObservation?: (
    observation: ConnectorRuntimeLifecycleObservation,
  ) => unknown;
}>;

type ConfigureInput = Readonly<{
  beforeEffect?: () => void;
  executablePath: string;
  executableSha256: string;
  tunnelId: string;
  credentialReference: string;
  mcp: Readonly<{
    electronPath: string;
    entryPath: string;
    launchContractPath: string;
  }>;
}>;

type StartInput = Readonly<{
  beforeEffect?: () => void;
  executablePath: string;
  executableSha256: string;
  connectorGeneration: number;
  computerGeneration: number;
  buildId: string;
  launchContractSha256: string;
}>;

type Effect = "configure" | "start" | "stop";

// How a call ended. A lost one never got its answer.
type Ended = Readonly<
  Partial<ComputerTunnelDone> & {
    status: ComputerTunnelDone["status"];
    lost?: true;
  }
>;

const withdrawalPollMillis = 50;
const pauseMillis = 100;
// A core that answers none of so many reads in a row, each past its deadline,
// is not waited for: what its jobs did stays unknown.
const silentReads = 6;
// The pauses before a sample that had no room is asked for again.
const resamplePausesMillis = [100, 200, 400];

const idle: ComputerTunnelState = Object.freeze({
  running: false,
  unresolved: false,
  stops: "0",
  revision: "0",
});

const pause = (millis: number) =>
  new Promise<void>((resolve) => setTimeout(resolve, millis));

export class SecureMcpConnectorRuntime {
  private state: ComputerTunnelState = idle;
  // The core that said the kept state: revisions compare within one core.
  private stateFrom: TunnelLink | null = null;
  // The core that was asked for a call: its tunnel is the one owned.
  private bound: TunnelLink | null = null;
  private lost: Effect | null = null;
  private uncertainStart: ConnectorStartResult | null = null;
  // Stops asked of this runtime. A call from before the last one is older.
  private stopsAsked = 0;
  private starting = 0;
  private readonly waiting = new Map<
    string,
    (done: ComputerTunnelDone | null) => void
  >();
  // Results that arrived before the answer naming their job.
  private readonly finished = new Map<string, ComputerTunnelDone>();
  // What says yes to a named job, and the questions that came before the name.
  private readonly answering = new Map<string, () => void>();
  private readonly asked = new Set<string>();
  private watching = false;
  // Reads that expired since the core last answered one.
  private expired = 0;

  constructor(
    private readonly options: Options,
    private readonly dependencies: Dependencies,
  ) {}

  async configure(input: ConfigureInput): Promise<void> {
    const unstopped = this.unstopped();
    if (this.lost !== null)
      throw new ConnectorRuntimeEffectUnknown(
        "CONNECTOR_CONFIGURE_OUTCOME_UNKNOWN",
      );
    admitted(unstopped, input.beforeEffect);
    await this.options.recheckExecution?.();
    admitted(unstopped, input.beforeEffect);
    const link = this.link();
    if (!link) throw new Error("CONNECTOR_CONFIGURE_FAILED");
    // The write may be under way when admission goes, so the answer is still
    // waited for: only Go knows whether anything was written.
    const done = await this.admittedCall(
      link,
      "configure",
      (admitted) =>
        link.tunnel.configure(
          {
            host: this.host(),
            executable: {
              path: input.executablePath,
              sha256: input.executableSha256,
            },
            tunnelId: input.tunnelId,
            credentialReference: input.credentialReference,
            electron: input.mcp.electronPath,
            entry: input.mcp.entryPath,
            launchContract: input.mcp.launchContractPath,
          },
          admitted,
        ),
      unstopped,
      input.beforeEffect,
    );
    if (done.status === "ok") return;
    if (done.status === "unknown")
      throw new ConnectorRuntimeEffectUnknown(
        "CONNECTOR_CONFIGURE_OUTCOME_UNKNOWN",
      );
    throw new Error(done.code ?? "CONNECTOR_CONFIGURE_FAILED");
  }

  hasUnresolvedEffect(): boolean {
    return this.lost !== null || this.state.unresolved;
  }

  async doctor(
    input: Readonly<{
      executablePath: string;
      executableSha256: string;
      beforeEffect?: () => void;
    }>,
  ): Promise<void> {
    admitted(this.unstopped(), input.beforeEffect);
    const link = this.link();
    if (!link) throw new Error("CONNECTOR_DOCTOR_FAILED");
    const done = await this.call(link, null, () =>
      link.tunnel.doctor({
        host: this.host(),
        executable: {
          path: input.executablePath,
          sha256: input.executableSha256,
        },
      }),
    );
    if (done.status !== "ok") throw new Error("CONNECTOR_DOCTOR_FAILED");
  }

  async start(input: StartInput): Promise<ConnectorStartResult> {
    const unstopped = this.unstopped();
    // The count of Stops that Go had named when the start was asked.
    const known = { core: this.bound, stops: this.state.stops };
    // A lost start is not authority to launch another child. Return the
    // original identity even when a later caller supplies new input.
    if (this.uncertainStart) return this.uncertainStart;
    admitted(unstopped, input.beforeEffect);
    if (this.lost === "configure")
      throw new Error("CONNECTOR_CONFIGURE_OUTCOME_UNKNOWN");
    if (this.lost === "stop") throw new Error("CONNECTOR_STOP_UNCONFIRMED");
    const notStarted: ConnectorStartResult = {
      state: "unreachable",
      runtimeGeneration: generation(input),
      code: "CONNECTOR_START_FAILED",
    };
    try {
      await this.options.recheckExecution?.();
    } catch {
      return notStarted;
    }
    admitted(unstopped, input.beforeEffect);
    const link = this.link();
    if (!link) return notStarted;
    // Another core counts from its own start.
    const stops =
      known.core && known.core !== link ? this.state.stops : known.stops;
    this.starting++;
    // Withdrawal ends the wait, not the ownership: the start stays Go's to
    // finish, and Stop's to end.
    const done = await new Promise<Ended>((resolve, reject) => {
      void this.admittedCall(
        link,
        "start",
        (admitted) =>
          link.tunnel.start(
            {
              host: this.host(),
              executable: {
                path: input.executablePath,
                sha256: input.executableSha256,
              },
              connectorGeneration: String(input.connectorGeneration),
              computerGeneration: String(input.computerGeneration),
              buildId: input.buildId,
              launchContractSha256: input.launchContractSha256,
              // Go withdraws this start once it has seen a later Stop.
              stops,
            },
            admitted,
          ),
        unstopped,
        input.beforeEffect,
        reject,
      )
        .finally(() => {
          this.starting--;
        })
        .then(resolve, reject);
    });
    if (
      done.status === "ok" &&
      done.outcome !== undefined &&
      done.runtimeGeneration !== undefined
    ) {
      if (done.outcome === "ready" && done.healthBaseUrl !== undefined)
        return {
          state: "ready",
          runtimeGeneration: done.runtimeGeneration,
          healthBaseUrl: done.healthBaseUrl,
        };
      return {
        state:
          done.outcome === "unreachable" ? "unreachable" : "outcome_unknown",
        runtimeGeneration: done.runtimeGeneration,
        code: done.code ?? "CONNECTOR_START_FAILED",
      };
    }
    if (done.status === "refused" || done.status === "failed")
      throw new Error(done.code ?? "CONNECTOR_START_FAILED");
    const unknown: ConnectorStartResult = {
      state: "outcome_unknown",
      runtimeGeneration:
        this.state.runtimeGeneration ?? notStarted.runtimeGeneration,
      code: "CONNECTOR_START_FAILED",
    };
    if (done.lost) this.uncertainStart = unknown;
    return unknown;
  }

  /** One readiness probe of the running tunnel. */
  async checkHealth(): Promise<boolean | null> {
    if (!this.state.running) return false;
    const seen = await this.observeTransport(
      this.state.runtimeGeneration ?? "",
    );
    return seen && seen.healthy;
  }

  /**
   * One transport sample of the runtime the caller supervises. Only Go judges
   * it, and a core that cannot be asked, or answers badly, leaves it unknown.
   * Null is a sample that was never taken: the call had no room or never left.
   */
  async observeTransport(runtimeGeneration: string): Promise<Readonly<{
    healthy: boolean;
    verdict: NonNullable<ComputerTunnelObservation["verdict"]>;
  }> | null> {
    for (let attempt = 0; ; attempt++) {
      try {
        const seen = await this.ask({ ready: runtimeGeneration });
        return {
          healthy: seen?.ready === true,
          verdict: seen?.verdict ?? "unknown",
        };
      } catch (error) {
        // An answer not yet here is no evidence either.
        if (error instanceof ReadExpiredError) return null;
        if (!notTaken(error)) return { healthy: false, verdict: "unknown" };
        const wait = resamplePausesMillis[attempt];
        if (wait === undefined) return null;
        await pause(wait);
      }
    }
  }

  async observePolling(): Promise<Readonly<{
    runtimeGeneration: string;
    samples: ComputerConnectorPollingSamples;
  }> | null> {
    if (!this.state.running) return null;
    const seen = await this.read({ polling: true });
    return seen?.polling ? Object.freeze({ ...seen.polling }) : null;
  }

  async observeHealth(): Promise<Readonly<{
    runtimeGeneration: string;
    expectedInstanceId: string;
    snapshot?: ComputerConnectorHealthSnapshot;
  }> | null> {
    if (!this.state.running || this.hasUnresolvedEffect()) return null;
    const seen = await this.read({ health: true });
    return seen?.health ? Object.freeze({ ...seen.health }) : null;
  }

  // Host composition must correlate this with its current runtime generation;
  // it is neither a group-closure receipt nor authority to start another child.
  getTunnelObservation(): Readonly<{
    state: "exited" | "outcome_unknown";
    runtimeGeneration: string;
  }> | null {
    const { exit, runtimeGeneration } = this.state;
    return exit && runtimeGeneration !== undefined
      ? Object.freeze({
          state: exit.exited ? "exited" : "outcome_unknown",
          runtimeGeneration,
        })
      : null;
  }

  // Publishing the existing durable Stop can end the tunnel before Stop is
  // asked. Go is told so first; this gives no admission and ends nothing.
  async observeStopAttempt<T>(operation: () => Promise<T>): Promise<T> {
    if (!this.state.running) return operation();
    await this.read({ closing: true });
    try {
      return await operation();
    } catch (error) {
      await this.read({ closing: false });
      throw error;
    }
  }

  async stop(): Promise<void> {
    this.stopsAsked++;
    if (this.lost !== null) throw new Error("CONNECTOR_STOP_UNCONFIRMED");
    // Nothing was ever asked of a core, so no tunnel of this process exists.
    if (!this.bound) return;
    const link = this.link();
    if (!link) {
      // The core that owned the tunnel is gone, and with it every way to ask.
      if (this.owned()) throw new Error("CONNECTOR_STOP_UNCONFIRMED");
      return;
    }
    const done = await this.call(link, "stop", () => link.tunnel.stop());
    // An end that Go could not prove is as final as a lost answer.
    if (done.status === "unknown") this.lost ??= "stop";
    if (done.status !== "ok") throw new Error("CONNECTOR_STOP_UNCONFIRMED");
  }

  isRunning(): boolean {
    return this.owned() || this.lost === "start";
  }

  /** Asks a picked file for its version and command surface. */
  async probe(
    input: Readonly<{
      executablePath: string;
      expectedDiscovery?: Readonly<{ canonicalPath: string; sha256: string }>;
    }>,
  ): Promise<TunnelClientProbe> {
    const expected = input.expectedDiscovery;
    const done = await this.inspect({
      executablePath: input.executablePath,
      ...(expected
        ? {
            expectedPath: expected.canonicalPath,
            expectedSha256: expected.sha256,
          }
        : {}),
    });
    if (
      done.canonicalPath === undefined ||
      done.sha256 === undefined ||
      done.version === undefined
    )
      throw new Error("TUNNEL_CLIENT_PROBE_FAILED");
    return {
      executablePath: done.canonicalPath,
      executableSha256: done.sha256,
      version: done.version,
      protocol: "openai-tunnel-client/v1",
    };
  }

  /** Confirms that a saved selection is still the same file. */
  async verify(
    input: Readonly<{ executablePath: string; executableSha256: string }>,
  ): Promise<void> {
    await this.inspect({
      executablePath: input.executablePath,
      expectedSha256: input.executableSha256,
      verifyOnly: true,
    });
  }

  private async inspect(
    selection: Readonly<{
      executablePath: string;
      expectedPath?: string;
      expectedSha256?: string;
      verifyOnly?: boolean;
    }>,
  ): Promise<Ended> {
    const link = this.link();
    if (!link) throw new Error("TUNNEL_CLIENT_PROBE_FAILED");
    const done = await this.call(link, null, () =>
      link.tunnel.probe({ host: this.host(), ...selection }),
    );
    if (done.status !== "ok")
      throw new Error(done.code ?? "TUNNEL_CLIENT_PROBE_FAILED");
    return done;
  }

  private host() {
    return {
      root: this.options.root,
      home: this.options.homePath,
      temp: this.options.tempPath,
    };
  }

  // Answers whether no Stop was asked since this call of it.
  private unstopped(): () => boolean {
    const asked = this.stopsAsked;
    return () => this.stopsAsked === asked;
  }

  private owned(): boolean {
    return this.state.running || this.starting > 0;
  }

  // The core to ask. A replaced core is another owner: it cannot answer for a
  // tunnel that the first one still owned as far as this process knows.
  private link(): TunnelLink | null {
    const core = this.dependencies.core();
    if (!core?.backendAvailable) return null;
    if (this.bound && this.bound !== core) {
      if (this.owned()) return null;
      this.bound = null;
      this.state = idle;
      this.finished.clear();
      this.answering.clear();
      this.asked.clear();
    }
    return core;
  }

  // One effect under the caller's admission. Go prepares it and then asks for
  // the yes for its job. The admission is asked right before each try to send
  // that yes, as before each try of the call itself; once it is gone no yes is
  // sent and Go is told. `left` hears the caller's error. After a Stop was asked
  // nothing more is sent either, and Go answers the job.
  private admittedCall(
    link: TunnelLink,
    effect: Effect,
    submit: (admitted: Admission) => Promise<TunnelSubmission>,
    unstopped: () => boolean,
    beforeEffect: (() => void) | undefined,
    left?: (error: unknown) => void,
  ): Promise<Ended> {
    let job: string | undefined;
    let gone = false;
    const withdraw = () => {
      if (job !== undefined) void link.tunnel.withdraw({ job });
    };
    const present = () => {
      if (gone) return false;
      try {
        beforeEffect?.();
        return true;
      } catch (error) {
        gone = true;
        clearInterval(timer);
        withdraw();
        left?.(error);
        return false;
      }
    };
    const admitted = () => unstopped() && present();
    // Only to end the wait early: no effect depends on it.
    const timer = beforeEffect && setInterval(present, withdrawalPollMillis);
    const yes = async (named: string) => {
      const answer = await link.tunnel.admit({ job: named }, admitted);
      // A yes whose answer was lost may have been taken.
      if (answer.status === "unknown") this.lose(named);
      // Go did not get it: without a word the job only waits for its time.
      else if (answer.status === "refused" && !gone) withdraw();
    };
    return this.call(
      link,
      effect,
      () => submit(admitted),
      (named) => {
        job = named;
        if (gone) withdraw();
        else if (this.asked.delete(named)) void yes(named);
        else this.answering.set(named, () => void yes(named));
      },
    ).finally(() => {
      clearInterval(timer);
      if (job !== undefined) this.answering.delete(job);
    });
  }

  // Ends the wait for a job with no answer: its outcome stays unknown.
  private lose(job: string): void {
    const resolve = this.waiting.get(job);
    this.waiting.delete(job);
    resolve?.(null);
  }

  private async call(
    link: TunnelLink,
    effect: Effect | null,
    submit: () => Promise<TunnelSubmission>,
    named?: (job: string) => void,
  ): Promise<Ended> {
    this.bound = link;
    const sent = await submit();
    if (sent.status === "refused") return sent;
    if (sent.status === "done") {
      named?.(sent.job);
      const done = await this.completion(link, sent.job);
      if (done) return done;
    }
    if (effect) this.lost ??= effect;
    return {
      status: "unknown",
      lost: true,
      ...(sent.status === "unknown" ? { code: sent.code } : {}),
    };
  }

  private completion(
    link: TunnelLink,
    job: string,
  ): Promise<ComputerTunnelDone | null> {
    const early = this.finished.get(job);
    if (early) {
      this.finished.delete(job);
      return Promise.resolve(early);
    }
    return new Promise((resolve) => {
      this.waiting.set(job, resolve);
      void this.watch(link);
    });
  }

  // Takes results and lifecycle reports for as long as there is something to
  // take: an unanswered call, or a tunnel that may end by itself.
  private async watch(link: TunnelLink): Promise<void> {
    if (this.watching) return;
    this.watching = true;
    this.expired = 0;
    // Whether the last read brought something: more may be queued behind it.
    let more = false;
    try {
      while (this.waiting.size > 0 || this.state.running || more) {
        let seen: ComputerTunnelObservation;
        try {
          seen = await this.look(link, { next: true });
        } catch (error) {
          // Its answer is still awaited; the next read goes on meanwhile.
          if (error instanceof ReadExpiredError) {
            if (++this.expired < silentReads) continue;
            break;
          }
          if (!notTaken(error)) break;
          await pause(pauseMillis);
          continue;
        }
        // Go waits for the next item itself; an empty answer that came at once
        // must not turn this into a busy loop.
        more = !!seen.done || !!seen.report || seen.admit !== undefined;
        if (!more) await pause(pauseMillis);
      }
    } finally {
      this.watching = false;
      for (const [job, resolve] of this.waiting) {
        this.waiting.delete(job);
        resolve(null);
      }
    }
  }

  // One read that keeps what Go says, and takes what came with it.
  private async look(
    link: TunnelLink,
    ask: ComputerTunnelObserve,
  ): Promise<ComputerTunnelObservation> {
    // An answer after its deadline still brings what it took from the queue.
    // Only the core that answers now says what the state is.
    const seen = await link.tunnel.observe(ask, (late) =>
      this.take(link, late),
    );
    this.take(link, seen);
    return seen;
  }

  // Keeps a newer state of this core, and what a read took from the queue,
  // however old the answer is.
  private take(link: TunnelLink, seen: ComputerTunnelObservation): void {
    this.expired = 0;
    if (
      (this.bound ?? link) === link &&
      (this.stateFrom !== link ||
        BigInt(seen.state.revision) > BigInt(this.state.revision))
    ) {
      this.state = seen.state;
      this.stateFrom = link;
    }
    if (seen.report) this.report(seen.report);
    if (seen.admit !== undefined) {
      const yes = this.answering.get(seen.admit);
      if (yes) yes();
      else this.asked.add(seen.admit);
    }
    if (seen.done) {
      const resolve = this.waiting.get(seen.done.job);
      if (resolve) {
        this.waiting.delete(seen.done.job);
        resolve(seen.done);
      } else this.finished.set(seen.done.job, seen.done);
    }
  }

  // A read that may simply fail: absent evidence, never a positive one.
  private async read(
    ask: ComputerTunnelObserve,
  ): Promise<ComputerTunnelObservation | null> {
    try {
      return await this.ask(ask);
    } catch {
      return null;
    }
  }

  // One read of the core, which says why it failed. Null is no core to ask.
  private async ask(
    ask: ComputerTunnelObserve,
  ): Promise<ComputerTunnelObservation | null> {
    const link = this.link();
    if (!link) return null;
    const seen = await this.look(link, ask);
    // A watch that a failed read ended is taken up again.
    if (this.state.running) void this.watch(link);
    return seen;
  }

  private report(report: ComputerTunnelReport): void {
    const observation = Object.freeze({
      source: report.source,
      event: report.event as ConnectorRuntimeLifecycleObservation["event"],
      code: report.code as ConnectorRuntimeLifecycleObservation["code"],
      state: report.state,
      phase: report.phase,
      runtimeGeneration: report.runtimeGeneration,
      exitCode: report.exitCode ?? null,
      signal: (report.signal ?? null) as NodeJS.Signals | null,
      forced: report.forced,
    });
    // A diagnostic can never change Start, Stop or ownership.
    try {
      void Promise.resolve(
        this.dependencies.onLifecycleObservation?.(observation),
      ).catch(() => undefined);
    } catch {
      /* The sink failed; the tunnel did not. */
    }
  }
}

function admitted(unstopped: () => boolean, beforeEffect?: () => void): void {
  try {
    if (!unstopped()) throw new Error("stopped");
    beforeEffect?.();
  } catch {
    throw new Error("CONNECTOR_ADMISSION_WITHDRAWN");
  }
}

// A call that the core never ran: it had no room for it, or it never left.
function notTaken(error: unknown): boolean {
  return (
    error instanceof RequestNotSentError ||
    (error instanceof BridgeError &&
      (error.code === "backpressure" || error.code === "handler_backpressure"))
  );
}

// The identity of a start that Go never named: unique, and derived from what
// was asked, as Go derives its own.
function generation(input: StartInput): string {
  return createHash("sha256")
    .update(
      [
        randomUUID(),
        input.executableSha256,
        String(input.connectorGeneration),
        String(input.computerGeneration),
        input.buildId,
        input.launchContractSha256,
      ].join("\0"),
    )
    .digest("hex");
}
