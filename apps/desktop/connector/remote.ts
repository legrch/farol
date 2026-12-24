import {
  BridgeError,
  ReadExpiredError,
  RequestNotSentError,
} from "../bridge/client.ts";
import type { ConnectionBridge } from "../bridge/connection.ts";
import type { TunnelBridge, TunnelSubmission } from "../bridge/tunnel.ts";
import type {
  ComputerConnectorHealthSnapshot,
  ComputerConnectorPollingSamples,
  ComputerTunnelDone,
  ComputerTunnelObservation,
  ComputerTunnelObserve,
  ComputerTunnelReport,
  ComputerTunnelState,
} from "../bridge/wire.ts";

// What the desktop reads of the one tunnel client, which Go alone configures,
// starts, watches and stops. This holds what Go last said, so that the callers
// that must answer at once can.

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

export type TunnelClientProbe = Readonly<{
  executablePath: string;
  executableSha256: string;
  version: string;
  protocol: "openai-tunnel-client/v1";
}>;

/** The Go core, as far as the tunnel needs it. */
export type TunnelLink = Readonly<{
  tunnel: Pick<TunnelBridge, "probe" | "observe">;
  // The connector as Go's owner of its starts and stops shows it.
  connection: Pick<ConnectionBridge, "seen">;
  backendAvailable: boolean;
}>;

type Options = Readonly<{
  root: string;
  homePath: string;
  tempPath: string;
}>;

type Dependencies = Readonly<{
  core: () => TunnelLink | null;
  onLifecycleObservation?: (
    observation: ConnectorRuntimeLifecycleObservation,
  ) => unknown;
}>;

// How a call ended. A lost one never got its answer.
type Ended = Readonly<
  Partial<ComputerTunnelDone> & {
    status: ComputerTunnelDone["status"];
    lost?: true;
  }
>;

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

type Known = Readonly<{
  running: boolean;
  unresolved: boolean;
  exit?: NonNullable<ComputerTunnelState["exit"]>;
}>;

type SupportedTunnel = Readonly<{
  current: boolean;
  running?: boolean;
  wasRunning?: boolean;
  unresolved: boolean;
  exit?: NonNullable<ComputerTunnelState["exit"]>;
}>;

export class SecureMcpConnectorRuntime {
  private state: ComputerTunnelState = idle;
  // The core that said the kept state: revisions compare within one core.
  private stateFrom: TunnelLink | null = null;
  // The core that was asked for a call: its tunnel is the one owned.
  private bound: TunnelLink | null = null;
  // The core whose end the host observed, and its tunnel with it.
  private ended: TunnelLink | null = null;
  // What was last known of the tunnel of an ended core.
  private past: Known | null = null;
  private readonly waiting = new Map<
    string,
    (done: ComputerTunnelDone | null) => void
  >();
  // Results that arrived before the answer naming their job.
  private readonly finished = new Map<string, ComputerTunnelDone>();
  // The core whose results and reports are being read.
  private watching: TunnelLink | null = null;
  // Reads that expired since the core last answered one.
  private expired = 0;

  constructor(
    private readonly options: Options,
    private readonly dependencies: Dependencies,
  ) {}

  /**
   * Forgets an ended core: the host observed that it exited. Nothing it showed
   * stands, what it still answers is not taken, and a call it left is unknown.
   * Called before `core()` gives a successor: it ends every call that waits.
   */
  reset(ended: TunnelLink): void {
    // Kept for the support report alone: nothing runs or is refused by it.
    const seen = ended.connection.seen;
    if (seen || this.stateFrom === ended) this.past = this.known(seen);
    this.ended = ended;
    this.bound = this.stateFrom = this.watching = null;
    this.state = idle;
    this.finished.clear();
    this.release();
  }

  hasUnresolvedEffect(): boolean {
    return this.state.unresolved || this.seen()?.unresolved === true;
  }

  /** One readiness probe of the running tunnel. */
  async checkHealth(): Promise<boolean | null> {
    if (!this.isRunning()) return false;
    const seen = await this.observeTransport(
      this.seen()?.runtimeGeneration ?? this.state.runtimeGeneration ?? "",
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
    if (!this.isRunning()) return null;
    const seen = await this.read({ polling: true });
    return seen?.polling ? Object.freeze({ ...seen.polling }) : null;
  }

  async observeHealth(): Promise<Readonly<{
    runtimeGeneration: string;
    expectedInstanceId: string;
    snapshot?: ComputerConnectorHealthSnapshot;
  }> | null> {
    if (!this.isRunning() || this.hasUnresolvedEffect()) return null;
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

  /**
   * The tunnel for the support report. It is current only where the core that
   * answers has shown it; otherwise it is what was last known, and says of
   * running only that it was. Null where no core ever showed it.
   */
  lastKnown(): SupportedTunnel | null {
    const core = this.dependencies.core();
    const shown =
      core !== this.ended &&
      (this.seen() !== undefined || (!!core && this.stateFrom === core));
    const known = shown ? this.known(this.seen()) : this.past;
    if (!known) return null;
    const { running, ...rest } = known;
    return shown && core?.backendAvailable
      ? { current: true, running, ...rest }
      : { current: false, wasRunning: running, ...rest };
  }

  private known(seen: TunnelLink["connection"]["seen"]): Known {
    const { exit } = this.state;
    return {
      running: seen?.running ?? this.state.running,
      unresolved: this.state.unresolved || seen?.unresolved === true,
      ...(exit ? { exit } : {}),
    };
  }

  // As Go's owner of the starts shows it; what the tunnel last said stands
  // where it shows nothing.
  isRunning(): boolean {
    return this.seen()?.running ?? this.state.running;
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
    const done = await this.call(link, () =>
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

  private seen() {
    const core = this.dependencies.core();
    return core === this.ended ? undefined : core?.connection.seen;
  }

  // The core to ask. A replaced core is another owner: it cannot answer for a
  // tunnel that the first one still owned as far as this process knows.
  private link(): TunnelLink | null {
    const core = this.dependencies.core();
    if (!core?.backendAvailable) return null;
    if (this.bound && this.bound !== core) {
      if (this.state.running) return null;
      this.bound = null;
      this.state = idle;
      this.finished.clear();
    }
    return core;
  }

  private async call(
    link: TunnelLink,
    submit: () => Promise<TunnelSubmission>,
  ): Promise<Ended> {
    this.bound = link;
    const sent = await submit();
    if (sent.status === "refused") return sent;
    if (sent.status === "done") {
      const done = await this.completion(link, sent.job);
      if (done) return done;
    }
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
    this.watching = link;
    this.expired = 0;
    // Whether the last read brought something: more may be queued behind it.
    let more = false;
    try {
      while (
        this.watching === link &&
        (this.waiting.size > 0 || this.state.running || more)
      ) {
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
        more = !!seen.done || !!seen.report;
        if (!more) await pause(pauseMillis);
      }
    } finally {
      // After a reset the calls that wait now are another core's.
      if (this.watching === link) {
        this.watching = null;
        this.release();
      }
    }
  }

  // No answer is coming for the calls that wait for one.
  private release(): void {
    for (const [job, resolve] of this.waiting) {
      this.waiting.delete(job);
      resolve(null);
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
    if (link === this.ended) return;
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

// A call that the core never ran: it had no room for it, or it never left.
function notTaken(error: unknown): boolean {
  return (
    error instanceof RequestNotSentError ||
    (error instanceof BridgeError &&
      (error.code === "backpressure" || error.code === "handler_backpressure"))
  );
}
