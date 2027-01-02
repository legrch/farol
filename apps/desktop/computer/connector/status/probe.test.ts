import { EventEmitter } from "node:events";
import { expect, it, vi } from "vitest";
import { unavailableConnectionStatus } from "../../../ipc/computer/status";
import type { ConnectionStatusCapture } from "../capture";
import type { ConnectorSupervisorPorts } from "../host";
import { connectorProbe } from "./probe";
import { ConnectionStatusTracker } from "./status";

it.each(["steady", "suspend", "resume"])(
  "settles two samples and removes both power listeners after %s",
  async (event) => {
    const power = new EventEmitter();
    const monitor = power as unknown as ReturnType<
      ConnectorSupervisorPorts["powerMonitor"]
    >;
    const original = { kind: "running" } as ConnectionStatusCapture;
    const tracker = new ConnectionStatusTracker({
      capture: () => original,
      current: () => true,
      observe: async () => null,
      now: Date.now,
      monotonic: () => performance.now(),
    });
    const sample = vi.spyOn(tracker, "sample");
    const channel = "farol-e2e-observe-connection";
    const events: EventEmitter = process;
    const before = events.listeners(channel);
    try {
      connectorProbe(
        { powerMonitor: () => monitor },
        {
          connectorConnection: tracker,
          captureConnectionStatus: () => original,
          connectionStatusCurrent: (capture) => capture === original,
          currentConnectionStatus: () => unavailableConnectionStatus,
        },
      );
      const result = new Promise((reply) => events.emit(channel, reply));
      if (event !== "steady") power.emit(event);
      expect(await result).toEqual(
        event === "steady"
          ? { settled: true, view: unavailableConnectionStatus }
          : { settled: false },
      );
      expect(sample).toHaveBeenCalledTimes(2);
      expect(power.listenerCount("suspend")).toBe(0);
      expect(power.listenerCount("resume")).toBe(0);
    } finally {
      for (const listener of events.listeners(channel))
        if (!before.includes(listener))
          events.removeListener(channel, listener as (reply: unknown) => void);
    }
  },
);
