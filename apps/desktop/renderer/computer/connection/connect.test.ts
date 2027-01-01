import { describe, expect, it, vi } from "vitest";
import type { WindowSnapshot } from "../../contract/snapshot";
import { connectMac } from "./connect";

const saved = { tunnelId: "synthetic-tunnel", secret: "" };
const typed = { tunnelId: "synthetic-tunnel", secret: "synthetic-key" };
const displayed = {
  buildId: "build",
  configuration: {
    status: "ready",
    settings: {
      revision: 17,
      computer: { computerId: "test" },
      setup: { connect: { outcomeUnknown: false } },
      connectors: { secureMcp: { generation: 1 } },
    },
  },
} as unknown as WindowSnapshot;

describe("connecting this Mac", () => {
  it.each([typed, saved])(
    "sends a single intention over the revision shown for $tunnelId",
    async (input) => {
      const run = vi.fn();
      await connectMac({ snapshot: displayed, run }, input);
      expect(run).toHaveBeenCalledTimes(1);
      expect(run).toHaveBeenCalledWith({
        kind: "connector.save-and-connect",
        operationId: expect.any(String),
        buildId: "build",
        revision: 17,
        computerId: "test",
        tunnelId: input.tunnelId,
        runtimeKey: input.secret,
      });
    },
  );
  it("binds the key to the displayed recovery without first asking about the helper", async () => {
    const run = vi.fn();
    const recovery = {
      generation: 4,
      revision: 17,
      tunnelId: "synthetic-tunnel",
    };
    const now = {
      ...displayed,
      configuration: {
        status: "ready",
        assessment: {
          recovery: {
            generation: "4",
            revision: "17",
            tunnelId: recovery.tunnelId,
          },
        },
        settings: {
          revision: 17,
          computer: { computerId: "test" },
          connectors: {
            secureMcp: {
              generation: 4,
              tunnelClient: null,
              runtime: null,
              challenge: null,
              attachment: null,
            },
          },
        },
      },
    } as unknown as WindowSnapshot;
    await connectMac({ snapshot: now, run }, typed);
    expect(run).toHaveBeenCalledTimes(1);
    expect(run).toHaveBeenCalledWith(
      expect.objectContaining({
        recovery,
        revision: 17,
        runtimeKey: typed.secret,
      }),
    );
  });
  it("sends nothing without settings", async () => {
    const run = vi.fn();
    await connectMac(
      {
        snapshot: { ...displayed, configuration: null },
        run,
      },
      typed,
    );
    expect(run).not.toHaveBeenCalled();
  });
});
