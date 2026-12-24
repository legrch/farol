import { BridgeError, RequestNotSentError } from "../bridge/client";
import type { SocketConnectorClient } from "../bridge/connector";
import { validate, type ComputerMemberState, type Json } from "../bridge/wire";

// Go holds a waiting read for five seconds. The read waits longer than any call
// that can be queued ahead of it, so that only a dead core fails it.
const observeTimeoutMs = 30_000;
// A read that nobody was asked is asked again after this long.
const unaskedRetryMs = 250;
// Go refuses a leave while a call of this member is still under way there, and
// one the process has given up on may be. It is asked again this often.
const busyRetries = 8;
const busyRetryMs = 250;

// The read never left this process, or the core did not take it.
const unasked = (error: unknown) =>
  error instanceof RequestNotSentError ||
  (error instanceof BridgeError && error.code === "handler_backpressure");

/**
 * This process's one connector connection as a member of the launch root. Go
 * admits it, fences its calls and says when a Stop arrived; what is kept here is
 * only what the process's own drain needs.
 */
export class ConnectorMember {
  private stopping = false;
  private closed = false;
  private handlers = 0;
  private idle: (() => void) | undefined;
  private readonly late = new Set<() => void>();

  private constructor(
    private readonly client: Pick<SocketConnectorClient, "request">,
  ) {}

  /** The first call of the connection. A refused join ends the process. */
  static async join(
    client: Pick<SocketConnectorClient, "request">,
    digest: string,
  ): Promise<ConnectorMember> {
    const member = new ConnectorMember(client);
    await member.call("computer.member.join", { digest });
    return member;
  }

  // Without a deadline of its own a call takes the connector stream's.
  private async call(method: string, body: Json, timeoutMs?: number) {
    const out = await this.client.request(
      method,
      body,
      timeoutMs === undefined ? {} : { timeoutMs },
    );
    if (out.status !== "ok")
      throw new BridgeError(
        out.status,
        out.code ?? "COMPUTER_MCP_LIFECYCLE_UNAVAILABLE",
      );
    return out;
  }

  /**
   * Asks again and again until a Stop arrives, then says so once. A read that
   * was asked and failed, or an ended connection, says nothing about a Stop, so
   * it counts as one.
   */
  async watch(stopped: () => void): Promise<void> {
    while (!this.closed) {
      try {
        const { data } = await this.call(
          "computer.member.observe",
          {},
          observeTimeoutMs,
        );
        if (
          !validate("ComputerMemberState", data) ||
          (data as unknown as ComputerMemberState).stopping !== false
        )
          break;
      } catch (error) {
        if (!unasked(error)) break;
        await new Promise((resolve) => setTimeout(resolve, unaskedRetryMs));
      }
    }
    // A process that is closing already hears nothing more.
    if (this.closed) return;
    this.stopping = true;
    stopped();
  }

  get closing(): boolean {
    return this.closed;
  }

  async isStopping(): Promise<boolean> {
    return this.stopping;
  }

  /** The last call of the connection, after every handler returned. */
  async leave(state: Readonly<{ effectsUnresolved: boolean }>): Promise<void> {
    for (let left = busyRetries; ; left -= 1) {
      try {
        await this.call("computer.member.leave", {
          effectsUnresolved: state.effectsUnresolved,
        });
        return;
      } catch (error) {
        if (
          left === 0 ||
          !(error instanceof BridgeError) ||
          error.code !== "COMPUTER_MCP_MEMBER_BUSY"
        )
          throw error;
        await new Promise((resolve) => setTimeout(resolve, busyRetryMs));
      }
    }
  }

  enterHandler(): (() => void) | null {
    if (this.closed) return null;
    this.handlers += 1;
    let done = false;
    return () => {
      if (done) return;
      done = true;
      this.handlers -= 1;
      if (this.handlers === 0) this.idle?.();
    };
  }

  /** No handler starts from here on. */
  closeHandlers(): void {
    this.closed = true;
  }

  onOverdue(late: () => void): () => void {
    this.late.add(late);
    return () => void this.late.delete(late);
  }

  /** Waits until every call under way is answered. After `ms` those left are
   * answered without their outcome. */
  answerHandlers(ms = 1_000): Promise<void> {
    if (this.handlers === 0) return Promise.resolve();
    return new Promise((resolve) => {
      const timer = setTimeout(() => {
        for (const late of this.late) late();
        resolve();
      }, ms);
      this.idle = () => {
        clearTimeout(timer);
        resolve();
      };
    });
  }

  async waitForHandlers(timeoutMs = 4_000): Promise<void> {
    const deadline = Date.now() + timeoutMs;
    while (this.handlers > 0) {
      if (Date.now() >= deadline)
        throw new Error("COMPUTER_MCP_HANDLERS_UNVERIFIED");
      await new Promise((resolve) => setTimeout(resolve, 25));
    }
  }
}
