import { BridgeError } from "../bridge/client";
import type { SocketConnectorClient } from "../bridge/connector";
import { validate, type ComputerMemberState, type Json } from "../bridge/wire";

// Go holds a waiting read for five seconds. The read waits longer than any call
// that can be queued ahead of it, so that only a dead core fails it.
const observeTimeoutMs = 30_000;

/**
 * This process's one connector connection as a member of the launch root. Go
 * admits it, fences its calls and says when a Stop arrived; what is kept here is
 * only what the process's own drain needs.
 */
export class ConnectorMember {
  private stopping = false;
  private closed = false;
  private handlers = 0;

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

  private async call(method: string, body: Json, timeoutMs = 10_000) {
    const out = await this.client.request(method, body, { timeoutMs });
    if (out.status !== "ok")
      throw new BridgeError(
        out.status,
        out.code ?? "COMPUTER_MCP_LIFECYCLE_UNAVAILABLE",
      );
    return out;
  }

  /**
   * Asks again and again until a Stop arrives, then says so once. A read that
   * fails says nothing about a Stop, so it counts as one.
   */
  async watch(stopped: () => void): Promise<void> {
    try {
      while (!this.closed) {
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
      }
    } catch {
      // The process closes below.
    }
    // A process that is closing already hears nothing more.
    if (this.closed) return;
    this.stopping = true;
    stopped();
  }

  async isStopping(): Promise<boolean> {
    return this.stopping;
  }

  /** The last call of the connection, after every handler returned. */
  async leave(state: Readonly<{ effectsUnresolved: boolean }>): Promise<void> {
    await this.call("computer.member.leave", {
      effectsUnresolved: state.effectsUnresolved,
    });
  }

  enterHandler(): (() => void) | null {
    if (this.closed) return null;
    this.handlers += 1;
    let done = false;
    return () => {
      if (done) return;
      done = true;
      this.handlers -= 1;
    };
  }

  /** No handler starts from here on. */
  closeHandlers(): void {
    this.closed = true;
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
