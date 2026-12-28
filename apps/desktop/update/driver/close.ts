// The end the owner asked for: the engine drains, and what the ports still run
// is waited for.
import { randomUUID } from "node:crypto";
import { ATTEMPTS, deadline, JOIN_MS, pause, type Channel } from "./channel.ts";
import type { Lifetime } from "./lifetime.ts";
import { NOTICE_OUTCOME_UNKNOWN } from "./loss.ts";
import type { Watch } from "./watch.ts";

export class Closing {
  private closing: Promise<void> | null = null;

  constructor(
    private readonly life: Lifetime,
    private readonly channel: Channel,
    private readonly watch: Watch,
  ) {}

  /** Resolves only on a close Go confirmed. */
  close(): Promise<void> {
    if (this.closing) return this.closing;
    this.life.closed = true;
    this.life.moved();
    return (this.closing = this.drain().finally(() => {
      this.life.ended = true;
    }));
  }

  private async drain(): Promise<void> {
    if (!this.life.started) return this.life.cancel();
    await this.life.serving;
    // Go is gone, and it left nothing whose end could be unknown.
    let confirmed = this.life.restartRequired;
    let refusals = 0;
    while (!this.life.lost) {
      const reply = await this.channel.call(
        "release.update.close",
        { deadlineMillis: deadline() },
        randomUUID(),
      );
      if (reply.kind === "ok") {
        confirmed = true;
        break;
      }
      const notRun =
        reply.kind === "busy" ||
        (reply.kind === "refused" && reply.code === "update_not_open");
      if (reply.kind !== "pending" && !(notRun && ++refusals < ATTEMPTS)) break;
      await pause(JOIN_MS);
    }
    await Promise.allSettled([...this.life.running]);
    if (this.life.lost) this.life.cancel();
    if (confirmed) await this.watch.refresh();
    if (!confirmed || this.life.noticeTimedOut)
      throw new Error(NOTICE_OUTCOME_UNKNOWN);
  }
}
