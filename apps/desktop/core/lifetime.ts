import { randomUUID } from "node:crypto";
import { BrowserPump, type BrowserDriver } from "../bridge/chat/browser.ts";
import { ChatBridge } from "../bridge/chat/chat.ts";
import type { Client } from "../bridge/client.ts";
import { exitSeenMillis } from "../bridge/ending.ts";
import { BridgeError } from "../bridge/errors.ts";
import type { CoreRetirementAcknowledged } from "../bridge/wire.ts";
import type { CoreBridges } from "./bridges.ts";
import { confirmFreshDrained, confirmFreshTerminal } from "./drain.ts";
import { acceptRetirementAck, acceptRetirementPrepared } from "./retirement.ts";

export type DesktopBrowserConnection = Readonly<{
  driver: BrowserDriver;
  // Synchronously revoke the exact host assignments before closing the pipe.
  // Revocation does not claim provider cancellation or clean module retirement.
  withdraw: () => void;
  // Destroys the views the connection opened, for a core that has ended.
  dispose?: () => void;
}>;

// The rejection a cleanup gives for an engine whose exit was observed and was
// not a clean one.
export const uncleanExit = (error: unknown): boolean =>
  error instanceof BridgeError &&
  error.code === "fresh_session_terminal_unconfirmed";

/** The rejection of a cleanup that waited for the exit in vain. */
const gaveUp = (error: unknown): boolean =>
  error instanceof BridgeError && error.code === "backend_cleanup_unconfirmed";

// The waits of close() at their longest: the drain or retirement reply, the
// retirement ACK, then the child's end. Quit keeps this much of its drain.
const CORE_DRAIN_REPLY_MS = 16_000;
const CORE_ACK_REPLY_MS = 1_000;
export const CORE_CLOSE_LIMIT_MS =
  CORE_DRAIN_REPLY_MS + CORE_ACK_REPLY_MS + exitSeenMillis;

type Polls = Readonly<{
  updates: Pick<CoreBridges["updates"], "cut" | "end">;
  connection: Pick<CoreBridges["connection"], "unfollow">;
  documents: Pick<CoreBridges["documents"], "stop" | "state">;
}>;

// The selected browser and every poll share one close attempt, including a
// failed start that never reached the first browser assignment.
export class CoreLifetime {
  private browser: DesktopBrowserConnection | undefined;
  private pump: BrowserPump | undefined;
  private chatBridge: ChatBridge | undefined;
  private closeResult: Promise<void> | undefined;
  private browserConnected = false;
  constructor(
    private readonly client: Client,
    private readonly polls: Polls,
    private readonly completeRetirement:
      ((ack: CoreRetirementAcknowledged) => Promise<void>) | undefined,
    private readonly freshSession: boolean,
  ) {}

  get closing(): boolean {
    return this.closeResult !== undefined;
  }
  connectBrowser(connection: DesktopBrowserConnection): void {
    if (this.browser || this.closeResult)
      throw new BridgeError("refused", "host_browser_already_selected");
    this.browser = connection;
    this.pump = new BrowserPump(this.client, connection.driver, (failure) => {
      console.warn(`FAROL_BROWSER_FAILURE ${JSON.stringify(failure)}`);
    });
    this.chatBridge = new ChatBridge(this.client);
    this.pump.start();
    this.browserConnected = true;
  }
  get chat(): ChatBridge {
    if (!this.chatBridge || this.closeResult || this.pump?.state !== "running")
      throw new BridgeError("unavailable", "host_chat_unavailable");
    return this.chatBridge;
  }
  // Exact child closure remains distinct from module/journal clean retirement.
  close(): Promise<void> {
    if (!this.closeResult) this.closeResult = this.closeOnce(true);
    return this.closeResult;
  }
  // Electron can still fail after this backend connects. Startup failure only
  // cleans the original resources; it must not mint a retirement or recorder.
  abortStartup(): Promise<void> {
    if (!this.closeResult) this.closeResult = this.closeOnce(false);
    return this.closeResult;
  }
  /** The engine is lost: no request of it that is still served acts on a page. */
  withdrawBrowser(): void {
    this.browser?.withdraw();
  }
  // Releases a core whose engine is gone: what a failed start releases, which
  // asks the engine nothing, and the views its browser opened. An engine that
  // crashed or was killed shows no clean exit, so that one rejection, which
  // follows the cleanup, is expected. So is that of a cleanup that had given up
  // before the exit came. Any other is passed on.
  async discard(): Promise<void> {
    const failures: unknown[] = [];
    await this.abortStartup().catch((error: unknown) => {
      if (!uncleanExit(error) && !(this.client.ended && gaveUp(error)))
        failures.push(error);
    });
    try {
      this.browser?.dispose?.();
    } catch (error) {
      failures.push(error);
    }
    if (failures.length > 0) throw failures[0];
  }
  private async closeOnce(retire: boolean): Promise<void> {
    // Quit leaves the core a bounded time: each call below keeps its own limit.
    let retirementError: unknown;
    // No poll of the updater may be out when Go quiesces and loses the pipe. A
    // core that is only released is asked nothing, and is not waited for.
    if (retire) await this.polls.updates.end();
    else this.polls.updates.cut();
    if (
      retire &&
      this.completeRetirement &&
      this.browserConnected &&
      !this.freshSession
    ) {
      try {
        const handoffId = randomUUID();
        const prepared = await this.client.request(
          "core.retirement.prepare",
          { handoffId },
          {
            operationId: randomUUID(),
            timeoutMs: CORE_DRAIN_REPLY_MS,
            deadlineAtMillis: Date.now() + CORE_DRAIN_REPLY_MS,
          },
        );
        const publication = acceptRetirementPrepared(handoffId, prepared);
        // Go has stopped idle polls after actual owner retirement. Preserve the
        // pipe for explicit ACK; do not use transport loss to stop this pump.
        await this.polls.connection.unfollow();
        await this.pump?.stop();
        if (this.pump && this.pump.state !== "stopped")
          throw new BridgeError(
            "unknown",
            "core_retirement_browser_unconfirmed",
          );
        await this.polls.documents.stop();
        if (this.polls.documents.state !== "stopped")
          throw new BridgeError(
            "unknown",
            "core_retirement_settings_unconfirmed",
          );
        const acknowledged = await this.client.request(
          "core.retirement.ack",
          {
            handoffId: publication.handoffId,
            receiptDigest: publication.receiptDigest,
          },
          {
            operationId: randomUUID(),
            timeoutMs: CORE_ACK_REPLY_MS,
            deadlineAtMillis: Date.now() + CORE_ACK_REPLY_MS,
          },
        );
        const ack = acceptRetirementAck(publication, acknowledged);
        await this.completeRetirement(ack);
      } catch (error) {
        retirementError = error;
      }
    }
    if (retirementError === undefined && retire && this.freshSession) {
      try {
        const result = await this.client.request(
          "core.fresh.close",
          {},
          {
            operationId: randomUUID(),
            timeoutMs: CORE_DRAIN_REPLY_MS,
            deadlineAtMillis: Date.now() + CORE_DRAIN_REPLY_MS,
          },
        );
        confirmFreshDrained(result);
        // Native quiescence wakes reciprocal reads without losing their replies.
        // Join every poll before EOF can cancel a still-writing Go poll worker.
        await Promise.all([
          this.pump?.stop(),
          this.polls.documents.stop(),
          this.polls.connection.unfollow(),
        ]);
        if (
          (this.pump && this.pump.state !== "stopped") ||
          this.polls.documents.state !== "stopped"
        )
          throw new BridgeError("unknown", "fresh_session_drain_unconfirmed");
      } catch (error) {
        retirementError = error;
      }
    }
    let withdrawalError: unknown;
    try {
      this.browser?.withdraw();
    } catch (error) {
      withdrawalError = error;
    }
    // Closing the same Client releases the outstanding bounded browser poll.
    // Do not wait up to its deadline before starting exact child cleanup.
    const results = await Promise.allSettled([
      this.pump?.stop(),
      this.polls.documents.stop(),
      this.polls.connection.unfollow(),
      this.freshSession
        ? this.client.closeAndObserve().then((terminal) => {
            confirmFreshTerminal(terminal);
          })
        : this.client.close(),
    ]);
    for (const result of results) {
      if (result.status === "rejected") throw result.reason;
    }
    if (retirementError !== undefined) throw retirementError;
    if (withdrawalError !== undefined) throw withdrawalError;
  }
}
