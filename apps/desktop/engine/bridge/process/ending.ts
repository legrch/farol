// The end of a connection and of its child. The first failure ends it, whatever
// comes after: it is told, every request under way ends with it, and a child of
// our own is asked to leave, killed if it does not, and watched until its exit is
// seen. Nothing here starts another one or sends anything again.
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { BridgeError } from "../errors.ts";
import {
  lifecycleCode,
  lifecycleObservation,
  type BackendLifecycleCode,
  type BackendLifecycleObservation,
  type ChildTerminalObservation,
  type LifecycleIdentity,
  type ResponseCorrelation,
} from "./lifecycle.ts";
import type { ClientEnd, Listeners } from "../listeners.ts";
import type { PendingCalls } from "../channel/pending.ts";
import type { Pipe } from "../channel/pipe.ts";

// How long an owned child has to end by itself once its input is closed, and by
// when its end must have been seen.
const exitMillis = 5_000;
export const exitSeenMillis = 6_000;

export type EndingParts = Readonly<{
  child: ChildProcessWithoutNullStreams;
  // Whether the child is ours to end.
  owned: boolean;
  // Whether the handshake was taken, read live.
  connected(): boolean;
  calls: Pick<PendingCalls, "size" | "end">;
  listeners: Pick<Listeners, "tellLost" | "tellEnded" | "forgetEvents">;
  pipe: Pick<Pipe, "detach">;
  identity: LifecycleIdentity | undefined;
  observed: ((observation: BackendLifecycleObservation) => unknown) | undefined;
}>;

export class Ending {
  private failed = false;
  private closeRequested = false;
  private childClosed = false;
  private terminal: ChildTerminalObservation | undefined;
  private endPhase: ClientEnd["phase"] = "startup";
  private endLimit: ReturnType<typeof setTimeout> | undefined;
  private terminalObservation: Promise<ChildTerminalObservation> | undefined;
  private forcedTermination = false;
  private cleanupPromise: Promise<void> | undefined;
  private cleanup: "none" | "pending" | "confirmed" | "unknown" = "none";
  private readonly lifecycle = new Map<
    BackendLifecycleObservation["event"],
    BackendLifecycleObservation
  >();

  constructor(private readonly parts: EndingParts) {}

  get stopped(): boolean {
    return this.failed;
  }

  get cleanupState(): "none" | "pending" | "confirmed" | "unknown" {
    return this.cleanup;
  }

  get lifecycleObservations(): readonly BackendLifecycleObservation[] {
    return Object.freeze([...this.lifecycle.values()]);
  }

  fail(
    code: string,
    state: "unknown" | "unavailable" = "unknown",
    correlation?: ResponseCorrelation,
  ): void {
    if (this.failed) return;
    const { calls, listeners, owned, pipe } = this.parts;
    this.failed = true;
    this.endPhase = this.phase;
    if (this.endPhase === "active") listeners.tellLost();
    // Closing a quiet transport is not an operation with an unknown result.
    // Outstanding requests, unexpected failures and unconfirmed child cleanup
    // retain their original UNKNOWN evidence; terminal observation is separate.
    if (!(
      this.closeRequested &&
      code === "client_closed" &&
      calls.size === 0
    )) {
      this.observeLifecycle(
        "failure",
        lifecycleCode(code),
        state === "unavailable" ? "unavailable" : "outcome_unknown",
        null,
        null,
        correlation,
      );
    }
    calls.end(state, code);
    if (!owned) {
      pipe.detach();
      listeners.forgetEvents();
    }
    // Admission cannot recover this pipe. Cleanup never resubmits work or proves
    // cancellation of a module-owned OS/provider operation.
    void this.terminateOwned().catch(() => {
      /* close() exposes unconfirmed cleanup. */
    });
    // Set here and not in the cleanup, which takes an exit code for an end.
    if (owned && !this.childClosed) {
      this.endLimit = setTimeout(
        () => this.tellEnd("unobserved"),
        exitSeenMillis,
      );
      this.endLimit.unref();
    }
  }

  /** The child could not be started, or not be reached. */
  childError(): void {
    this.fail(
      "backend_unavailable",
      this.parts.child.pid === undefined ? "unavailable" : "unknown",
    );
  }

  /** The exit of the original child was seen. */
  childClose(exitCode: number | null, signal: NodeJS.Signals | null): void {
    this.terminal = Object.freeze({
      exitCode,
      signal,
      forced: this.forcedTermination,
    });
    this.childClosed = true;
    this.observeLifecycle(
      "child-close",
      this.closeRequested &&
        exitCode === 0 &&
        signal === null &&
        !this.forcedTermination
        ? "backend_requested_clean_exit"
        : "backend_child_closed",
      "observed",
      exitCode,
      signal,
    );
    this.fail("backend_unavailable");
    clearTimeout(this.endLimit);
    // Told as seen once the cleanup is over, also where it had given up
    // before the exit came.
    const { terminal } = this;
    const tell = (): void => this.tellEnd(terminal);
    void this.terminateOwned().then(tell, tell);
  }

  async close(): Promise<void> {
    this.closeRequested = true;
    this.fail("client_closed");
    this.parts.listeners.forgetEvents();
    await this.terminateOwned();
  }

  /**
   * Ends an engine that is still starting and sees it leave. Nothing was asked
   * of it, and what its start wrote the next one finishes or removes, as after
   * any kill: true when the signal ended it, or it had left cleanly. One that
   * had failed by itself, or had to be killed, proves nothing.
   */
  async abandon(): Promise<boolean> {
    const { child, owned } = this.parts;
    if (!owned) throw new BridgeError("refused", "backend_child_not_owned");
    if (child.exitCode === null && child.signalCode === null)
      child.kill("SIGTERM");
    await this.close();
    return child.exitCode === 0 || child.signalCode === "SIGTERM";
  }

  // Repeated observation returns the same retained facts without another signal.
  // exitCode/signalCode properties or cleanupState alone are not this witness.
  closeAndObserve(): Promise<ChildTerminalObservation> {
    if (!this.terminalObservation)
      this.terminalObservation = this.closeAndObserveOnce();
    return this.terminalObservation;
  }

  private async closeAndObserveOnce(): Promise<ChildTerminalObservation> {
    if (!this.parts.owned)
      throw new BridgeError("refused", "backend_child_not_owned");
    await this.close();
    if (!this.childClosed || !this.terminal)
      throw new BridgeError("unknown", "backend_terminal_unobserved");
    return this.terminal;
  }

  private terminateOwned(): Promise<void> {
    const { child, owned } = this.parts;
    if (!owned) return Promise.resolve();
    if (this.cleanupPromise) return this.cleanupPromise;
    if (
      this.childClosed ||
      child.exitCode !== null ||
      child.signalCode !== null
    ) {
      this.cleanup = "confirmed";
      child.stdin.destroy();
      child.stdout.destroy();
      child.stderr.destroy();
      return Promise.resolve();
    }
    this.cleanup = "pending";
    this.cleanupPromise = new Promise<void>((resolve, reject) => {
      const kill = setTimeout(() => {
        this.forcedTermination = true;
        child.kill("SIGKILL");
      }, exitMillis);
      const deadline = setTimeout(() => {
        clearTimeout(kill);
        this.cleanup = "unknown";
        this.observeLifecycle(
          "cleanup-unknown",
          "backend_cleanup_unconfirmed",
          "outcome_unknown",
        );
        reject(new BridgeError("unknown", "backend_cleanup_unconfirmed"));
      }, exitSeenMillis);
      child.once("close", () => {
        clearTimeout(kill);
        clearTimeout(deadline);
        this.cleanup = "confirmed";
        resolve();
      });
      child.stdin.end();
    });
    return this.cleanupPromise;
  }

  private tellEnd(terminal: ClientEnd["terminal"]): void {
    this.parts.listeners.tellEnded({ phase: this.endPhase, terminal });
  }

  private get phase(): ClientEnd["phase"] {
    return this.closeRequested
      ? "closing"
      : this.parts.connected()
        ? "active"
        : "startup";
  }

  private observeLifecycle(
    event: BackendLifecycleObservation["event"],
    code: BackendLifecycleCode,
    state: BackendLifecycleObservation["state"],
    exitCode: unknown = null,
    signal: unknown = null,
    correlation?: ResponseCorrelation,
  ): void {
    if (this.lifecycle.has(event)) return;
    const observation = lifecycleObservation({
      event,
      code,
      state,
      phase: this.phase,
      exitCode,
      signal,
      forced: this.forcedTermination,
      identity: this.parts.identity,
      ...(correlation ? { correlation } : {}),
    });
    this.lifecycle.set(event, observation);
    try {
      void Promise.resolve(this.parts.observed?.(observation)).catch(
        () => undefined,
      );
    } catch {
      // Diagnostics cannot alter original cleanup, admission or UNKNOWN.
    }
  }
}
