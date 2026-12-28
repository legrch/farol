import fs from "node:fs";
import vm from "node:vm";
import { stripTypeScriptTypes } from "node:module";
import { parse } from "@babel/parser";
import { expect, it } from "vitest";
import { ConnectionStatusTracker } from "../../apps/desktop/connector/status.ts";
import { connectorStatus } from "../../apps/desktop/connector/supervisor.ts";
import {
  connectionState,
  connectionTone,
} from "../../apps/desktop/ipc/computer/tone.ts";
import { connectorHost } from "../support/connector-host.ts";

// Exercise the actual supervisor capture/current functions against a
// controlled Go observation. This does not claim native tray or provider acceptance.
function functions(path, names) {
  const source = fs.readFileSync(path, "utf8");
  const tree = parse(source, { sourceType: "module", plugins: ["typescript"] });
  return names
    .map((name) => {
      const node = tree.program.body.find(
        (entry) =>
          (entry.type === "FunctionDeclaration" && entry.id?.name === name) ||
          (entry.type === "ExportNamedDeclaration" &&
            entry.declaration?.id?.name === name),
      );
      if (!node) throw Error(`Missing ${name}`);
      return source.slice(node.start, node.end).replace(/^export /u, "");
    })
    .join("\n");
}

it("keeps a healthy observation through manual admission but invalidates real loss", async () => {
  const context = {
    connectorTaskAdmission: false,
    connectorTaskAdmissionPurpose: null,
    running: true,
    generation: 1,
    captureOwnerStopped: () => null,
    captureConnectorHealth: () =>
      context.running ? { generation: context.generation } : null,
    connectorHealthCurrent: (original) =>
      context.running && original.generation === context.generation,
    ownerStoppedCurrent: () => false,
  };
  const host = connectorStatus(connectorHost(context), context);
  const icon = vm.runInNewContext(
    stripTypeScriptTypes(
      `${functions("apps/desktop/shell/tray.ts", ["menuBarIconState"])}; menuBarIconState`,
    ),
  );
  // The icon of a running connection, read as the menu bar reads it.
  const tone = () =>
    connectionTone(
      connectionState({
        runtime: context.running ? "running" : "stopped",
        held: true,
        current: context.running,
        looking: false,
        transport: tracker.view().state,
      }),
    );
  let now = 200000;
  const tracker = new ConnectionStatusTracker({
    capture: host.captureConnectionStatus,
    current: host.connectionStatusCurrent,
    observe: async () => ({
      binding: {
        profileId: "p",
        backendGeneration: "b",
        buildId: "b",
        runtimeId: "r",
        connectorGeneration: "1",
      },
      expectedInstanceId: "i",
      sampleAtMillis: "200000",
      state: "recent_transport",
      reason: "recent_poll_success",
      observedAtMillis: "200000",
      validUntilMillis: "245000",
      lastPollSuccessMillis: "199000",
      localReady: true,
    }),
    now: () => now,
    monotonic: () => now - 200000,
  });
  await tracker.sample();
  context.connectorTaskAdmission = true;
  context.connectorTaskAdmissionPurpose = "manual-diagnostic";
  expect(host.connectionAdmissionInProgress()).toBe(false);
  expect(tracker.view().state).toBe("recent_transport");
  expect(icon(tone(), true)).toBe("filled");
  context.generation++;
  // The observation is lost; a client that runs is still a connection, and
  // nothing is attached until a poll is seen again.
  expect(tracker.view().state).toBe("unobserved");
  expect(icon(tone(), false)).toBe("hollow");
  context.connectorTaskAdmissionPurpose = null;
  expect(host.captureConnectionStatus()).toBeNull();
  context.connectorTaskAdmission = false;
  context.running = false;
  expect(host.captureConnectionStatus()).toBeNull();
  expect(icon(tone(), true)).toBe("attention");
  now = 245000;
  expect(tracker.view().state).toBe("unobserved");
});
