import { expect, it, vi } from "vitest";
import type { Client } from "../bridge/client.ts";
import { CoreBridges } from "./bridges.ts";

class TestBridges extends CoreBridges {
  constructor(client: Client, buildId: string) {
    super(client, buildId);
  }
  get binding() {
    return this.connector?.currentBinding;
  }
}

it("reads the live connection on each lookup and drops a different build", () => {
  const verifiedContext = {
    profileId: "00000000-0000-4000-8000-00000000000a",
    backendGeneration: "backend-one",
  };
  const client = { verifiedContext } as Client;
  const bridges = new TestBridges(client, "build");
  const session = vi.spyOn(bridges.connection, "session", "get");
  const binding = {
    ...verifiedContext,
    buildId: "build",
    runtimeId: "runtime",
    connectorGeneration: "generation",
  };
  expect(bridges.binding).toBeUndefined();
  session.mockReturnValue({ open: true, binding });
  expect(bridges.binding).toBe(binding);
  session.mockReturnValue({
    open: true,
    binding: { ...binding, buildId: "other" },
  });
  expect(bridges.binding).toBeUndefined();
});
