import type { LifetimeBridge } from "../../engine/bridge/computer/lifetime";
export class ComputerLifetime {
  constructor(private readonly core: () => LifetimeBridge | null) {}

  /** Whether the fresh start of this core found an interrupted shell command. */
  async hasInterruptedShellHistory(): Promise<boolean> {
    const link = this.core();
    if (!link) return false;
    return (await link.observe()).interrupted;
  }
}
