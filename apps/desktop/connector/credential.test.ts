import { describe, expect, it, vi } from "vitest";
import { settleConnectorCredential } from "./credential";

function fixture(saved: string, held: string, status = "ready") {
  const recordSecureMcpCredential = vi.fn(async () => undefined);
  const forgetStore = vi.fn();
  return {
    recordSecureMcpCredential,
    forgetStore,
    ports: {
      store: { status: async () => held },
      configuration: {
        snapshot: () => ({
          status,
          settings: { connectors: { secureMcp: { credential: saved } } },
        }),
        recordSecureMcpCredential,
      },
      forgetStore,
    } as never,
  };
}

describe("connector credential at startup", () => {
  it("records only a changed credential in ready settings", async () => {
    const changed = fixture("absent", "stored");
    await settleConnectorCredential(changed.ports);
    expect(changed.recordSecureMcpCredential).toHaveBeenCalledWith("stored");
    for (const unchanged of [
      fixture("stored", "stored"),
      fixture("absent", "stored", "error"),
    ]) {
      await settleConnectorCredential(unchanged.ports);
      expect(unchanged.recordSecureMcpCredential).not.toHaveBeenCalled();
      expect(unchanged.forgetStore).not.toHaveBeenCalled();
    }
  });

  it("forgets a store it cannot read", async () => {
    const broken = fixture("absent", "stored");
    broken.recordSecureMcpCredential.mockRejectedValueOnce(new Error("x"));
    await expect(
      settleConnectorCredential(broken.ports),
    ).resolves.toBeUndefined();
    expect(broken.forgetStore).toHaveBeenCalledTimes(1);
  });
});
