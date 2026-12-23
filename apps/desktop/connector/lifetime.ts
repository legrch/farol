import { LifetimeFailure, type LifetimeBridge } from "../bridge/lifetime";

// A release the core never took is sent again, this often and this far apart.
const releaseAttempts = 8;
const releaseRetryMs = 250;

/**
 * What the desktop asks of the Computer launch root, which the core owns: the
 * execution fence that an update holds alone, and what the start of the core
 * found. The one thing kept is which core was asked: another one is not asked in
 * its place.
 */
export class ComputerLifetime {
  private bound: LifetimeBridge | null = null;

  constructor(private readonly core: () => LifetimeBridge | null) {}

  /** Whether the fresh start of this core found an interrupted shell command. */
  async hasInterruptedShellHistory(): Promise<boolean> {
    const link = this.core();
    if (!link) return false;
    return (await link.observe()).interrupted;
  }

  /** Runs `work` with the execution fence held alone. */
  async drained<T>(work: () => Promise<T>): Promise<T> {
    const link = this.core();
    if (!link || (this.bound && link !== this.bound))
      throw new Error("COMPUTER_MCP_LIFECYCLE_UNAVAILABLE");
    this.bound = link;
    await link.drain();
    try {
      return await work();
    } finally {
      await release(link);
    }
  }
}

/** A fence that may still be held is never taken for released. */
async function release(link: LifetimeBridge): Promise<void> {
  for (let attempt = 1; ; attempt += 1) {
    try {
      return await link.release();
    } catch (error) {
      const unsent =
        error instanceof LifetimeFailure && error.answer === "unsent";
      if (!unsent || attempt === releaseAttempts) throw error;
      await new Promise((resolve) => setTimeout(resolve, releaseRetryMs));
    }
  }
}
