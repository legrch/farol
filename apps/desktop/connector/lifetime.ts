import {
  LifetimeFailure,
  LifetimeUnanswered,
  type LaunchRevision,
  type LifetimeBridge,
} from "../bridge/lifetime";

// A release the core never took is sent again, this often and this far apart.
const releaseAttempts = 8;
const releaseRetryMs = 250;

/**
 * The desktop's hold on the Computer launch root, which the core owns. What is
 * kept here is only which core was asked, and the newest revision of its Stops
 * that it answered: a Stop asked of a core that is gone stays unconfirmed for
 * this run, like the tunnel's.
 */
export class ComputerLifetime {
  private bound: LifetimeBridge | null = null;
  private lost = false;
  private seen: LaunchRevision | null = null;

  constructor(private readonly core: () => LifetimeBridge | null) {}

  /**
   * Admits the members of one new launch contract. The revision is read now, so
   * that a Stop asked after this preparation wins over it.
   */
  async prepare(digest: string): Promise<void> {
    const link = this.effect();
    const now = await this.observed(link);
    await this.ask((owner) => owner.prepare(digest, now), link);
  }

  /**
   * Whether there is no core to ask and none was ever asked: nothing of this run
   * can be a member of the root.
   */
  untouched(): boolean {
    return this.bound === null && this.core() === null;
  }

  async beginStop(): Promise<void> {
    const link = this.stoppable();
    if (link) this.seen = await this.ask((owner) => owner.stop(), link, true);
  }

  async waitForStop(): Promise<void> {
    const link = this.stoppable();
    if (link) await this.ask((owner) => owner.wait(), link, true);
  }

  /** A Stop is proven by a core that looked at the root, or it is not. */
  async confirmStop(): Promise<void> {
    const link = this.stoppable();
    if (!link) throw new Error("COMPUTER_MCP_LIFECYCLE_UNAVAILABLE");
    // A later Stop than the one this desktop knows of is not confirmed by it.
    const seen = this.seen ?? (await this.observed(link));
    await this.ask((owner) => owner.confirm(seen), link, true);
  }

  /**
   * A Stop that nobody proved. One whose core is gone never will be, and
   * without a core nobody looked at what an earlier run left.
   */
  async hasUnconfirmedStop(): Promise<boolean> {
    if (this.gone()) return true;
    const link = this.core();
    if (!link) return true;
    return (await this.observed(link)).unconfirmed;
  }

  /** The acknowledgement of this run's newest Stop, or nothing. */
  async confirmedOriginalStop(): Promise<Readonly<{
    lifecycleId: string;
    stopRevision: string;
    preparationRevision: string;
  }> | null> {
    const link = this.gone() ? null : this.core();
    if (!link) return null;
    const { proof } = await this.observed(link);
    return proof ? Object.freeze({ ...proof }) : null;
  }

  /** Whether the fresh start of this core found an interrupted shell command. */
  async hasInterruptedShellHistory(): Promise<boolean> {
    const link = this.core();
    if (!link) return false;
    return (await link.observe()).interrupted;
  }

  /** Runs `work` with the execution fence held alone. */
  async drained<T>(work: () => Promise<T>): Promise<T> {
    const link = this.effect();
    await this.ask((owner) => owner.drain(), link, true);
    try {
      return await work();
    } finally {
      await this.release(link);
    }
  }

  async clearReceipt(): Promise<void> {
    await this.ask((link) => link.clearReceipt(), this.effect());
  }

  async confirmReceipt(parentOperationId: string, effectId: string) {
    return this.ask(
      (link) => link.confirmReceipt(parentOperationId, effectId),
      this.effect(),
    );
  }

  /** A fence that may still be held is never taken for released. */
  private async release(link: LifetimeBridge): Promise<void> {
    for (let attempt = 1; ; attempt += 1) {
      try {
        return await this.ask((owner) => owner.release(), link);
      } catch (error) {
        const unsent =
          error instanceof LifetimeFailure && error.answer === "unsent";
        if (!unsent || attempt === releaseAttempts) {
          this.lost = true;
          throw error;
        }
        await new Promise((resolve) => setTimeout(resolve, releaseRetryMs));
      }
    }
  }

  private async observed(link: LifetimeBridge) {
    const state = await this.ask((owner) => owner.observe(), link);
    this.seen = state;
    return state;
  }

  private gone(): boolean {
    if (this.bound && this.core() !== this.bound) this.lost = true;
    return this.lost;
  }

  /**
   * The core a change is asked of. Without one it is refused, and so it is once
   * the core that was asked is gone: another one is not asked in its place.
   */
  private effect(): LifetimeBridge {
    const link = this.core();
    if (!link || (this.bound && link !== this.bound))
      throw new Error("COMPUTER_MCP_LIFECYCLE_UNAVAILABLE");
    return link;
  }

  /** The core a Stop is asked of, or none when none was ever asked. */
  private stoppable(): LifetimeBridge | null {
    if (this.gone()) throw new Error("COMPUTER_MCP_LIFECYCLE_UNCONFIRMED");
    return this.core();
  }

  /**
   * An unanswered call leaves the run unconfirmed, and so does an unknown answer
   * to a call that decides a Stop or holds the fence.
   */
  private async ask<T>(
    call: (link: LifetimeBridge) => Promise<T>,
    link: LifetimeBridge,
    decides = false,
  ): Promise<T> {
    this.bound = link;
    try {
      return await call(link);
    } catch (error) {
      if (
        error instanceof LifetimeUnanswered ||
        (decides &&
          error instanceof LifetimeFailure &&
          error.answer === "unknown")
      )
        this.lost = true;
      throw error;
    }
  }
}
