import { describe, expect, it, vi } from "vitest";
import type { ConnectionStatusCapture } from "../connector/capture";
import { menuBarAttached, type MenuBarAttachedPorts } from "./attached";

const gates = vi.hoisted(() => ({
  uncertain: false,
  runtime: true,
  confirmed: true,
}));
vi.mock("../ipc/configuration/uncertainty", () => ({
  connectorRuntimeUncertain: () => gates.uncertain,
}));
vi.mock("../ipc/computer/onboarding", () => ({
  onboardingFacts: () => ({
    runtimeCurrent: gates.runtime,
    confirmed: gates.confirmed,
  }),
}));

// The attached predicate over recording owners: every condition must hold, and
// each owner is read in the order the menu bar always read them.

const running = { kind: "running", original: {} } as ConnectionStatusCapture;

function settings(
  overrides: { pendingEdit?: unknown; outcomeUnknown?: boolean } = {},
) {
  return {
    computer: { pendingEdit: overrides.pendingEdit ?? null },
    setup: { computer: { outcomeUnknown: overrides.outcomeUnknown ?? false } },
  };
}

function ports(
  log: string[],
  overrides: Partial<MenuBarAttachedPorts> = {},
  snapshot: unknown = {
    status: "ready",
    settings: settings(),
    steps: { connection: true },
  },
) {
  const owners: MenuBarAttachedPorts = {
    captureConnectionStatus: () => {
      log.push("capture");
      return running;
    },
    connectionStatusCurrent: () => true,
    configuration: () => ({ snapshot: () => snapshot }) as never,
    workspaceMutationOccupied: () => false,
    buildId: "build-1",
    ...overrides,
  };
  return owners;
}

describe("menuBarAttached", () => {
  it("is attached only for a recent transport with every condition met", () => {
    gates.uncertain = false;
    gates.runtime = gates.confirmed = true;
    const attached = menuBarAttached(ports([]));
    expect(attached("recent_transport")).toBe(true);
    expect(attached("offline" as never)).toBe(false);
  });

  it("captures the connection before it reads the configuration", () => {
    const log: string[] = [];
    menuBarAttached(
      ports(log, { configuration: () => (log.push("config"), null) }),
    )("recent_transport");
    expect(log).toEqual(["capture", "config"]);
  });

  it.each([
    ["no running capture", { captureConnectionStatus: () => null }],
    ["a stale capture", { connectionStatusCurrent: () => false }],
    [
      "an occupied workspace mutation",
      { workspaceMutationOccupied: () => true },
    ],
    ["no configuration", { configuration: () => null }],
  ])("is not attached with %s", (_name, overrides) => {
    gates.uncertain = false;
    gates.runtime = gates.confirmed = true;
    expect(menuBarAttached(ports([], overrides))("recent_transport")).toBe(
      false,
    );
  });

  it("is not attached without the published connection step", () => {
    gates.uncertain = false;
    gates.runtime = gates.confirmed = true;
    for (const steps of [undefined, { connection: false }]) {
      const held = ports(
        [],
        {},
        { status: "ready", settings: settings(), steps },
      );
      expect(menuBarAttached(held)("recent_transport")).toBe(false);
    }
  });

  it("is not attached for a pending edit, unknown outcome, uncertain or old runtime, or unconfirmed app", () => {
    gates.uncertain = false;
    gates.runtime = gates.confirmed = true;
    const pending = ports(
      [],
      {},
      {
        status: "ready",
        settings: settings({ pendingEdit: {} }),
      },
    );
    expect(menuBarAttached(pending)("recent_transport")).toBe(false);
    const unknown = ports(
      [],
      {},
      {
        status: "ready",
        settings: settings({ outcomeUnknown: true }),
      },
    );
    expect(menuBarAttached(unknown)("recent_transport")).toBe(false);
    gates.uncertain = true;
    expect(menuBarAttached(ports([]))("recent_transport")).toBe(false);
    gates.uncertain = false;
    gates.confirmed = false;
    expect(menuBarAttached(ports([]))("recent_transport")).toBe(false);
    gates.confirmed = true;
    gates.runtime = false;
    expect(menuBarAttached(ports([]))("recent_transport")).toBe(false);
  });
});
