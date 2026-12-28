import { describe, expect, it, vi } from "vitest";
import type { ProductConfigurationCommand } from "../../../../../src/pkg/product-settings/contract";
import { STOP_INTENT } from "../../../../../src/ui/renderer/command-eligibility";
import type {
  Intent,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
import { connectMac } from "./connect";

const destination = { area: "setup", setupStep: "connection" };
const readiness = { verified: null, outcomeUnknown: false };
const saved = { tunnelId: "synthetic-tunnel", secret: "" };
const typed = { tunnelId: "synthetic-tunnel", secret: "synthetic-key" };

function snapshot({
  client = true,
  runtime = null as object | null,
  computerId = "c",
  intents = {} as Record<string, Intent>,
  buildId = "build",
  at = destination,
} = {}): WindowSnapshot {
  return {
    status: "current",
    runtime: "ready",
    buildId,
    destination: at,
    evidence: null,
    activity: [],
    update: { phase: "idle" },
    intents,
    configuration: {
      status: "ready",
      settings: {
        computer: { computerId, generation: 1, workspaces: [] },
        setup: {
          journey: { dismissed: false },
          chatgpt: readiness,
          computer: readiness,
          connect: readiness,
          hosts: readiness,
          verify: readiness,
        },
        connectors: {
          secureMcp: {
            tunnelId: "synthetic-tunnel",
            generation: 1,
            tunnelClient: client ? {} : null,
            runtime,
            chatgptApp: null,
            challenge: null,
            attachment: null,
            lastVerifiedAttachment: null,
          },
        },
      },
    },
  } as unknown as WindowSnapshot;
}

function fixture(first = snapshot()) {
  let current = first;
  const answers: Partial<Record<string, Partial<Intent>>> = {};
  const after: Partial<Record<string, () => void>> = {};
  const commands: ProductConfigurationCommand[] = [];
  const port = {
    snapshot: () => current,
    run: vi.fn(async (command: ProductConfigurationCommand) => {
      commands.push(command);
      after[command.kind]?.();
      return {
        id: command.kind,
        state: "applied",
        code: null,
        ...answers[command.kind],
      } as Intent;
    }),
  };
  return {
    port,
    answers,
    after,
    kinds: () => commands.map((command) => command.kind),
    commands,
    set: (next: WindowSnapshot) => {
      current = next;
    },
  };
}
const stopSent = () =>
  snapshot({
    intents: { [STOP_INTENT]: { id: STOP_INTENT, state: "applied" } as Intent },
  });

describe("connecting this Mac", () => {
  it("saves a typed key and checks, without returning the key", async () => {
    const f = fixture();
    expect(await connectMac(f.port, typed)).toBeUndefined();
    expect(f.kinds()).toEqual([
      "connector.save-and-connect",
      "connector.check-health",
    ]);
    expect(f.commands[0]).toMatchObject({
      buildId: "build",
      runtimeKey: "synthetic-key",
    });
    expect(f.commands[0]).not.toHaveProperty("recovery");
  });

  it("stops its own connection before saving another key", async () => {
    const f = fixture(snapshot({ runtime: {} }));
    f.after["connector.stop"] = () => f.set(stopSent());
    await connectMac(f.port, typed);
    // The snapshot the fixture moved to is of the same page and computer.
    expect(f.kinds()).toEqual([
      "connector.stop",
      "connector.save-and-connect",
      "connector.check-health",
    ]);
  });

  it("starts a saved connection, or repairs one that runs", async () => {
    const start = fixture();
    await connectMac(start.port, saved);
    expect(start.kinds()).toEqual([
      "connector.start",
      "connector.check-health",
    ]);
    const repair = fixture(snapshot({ runtime: {} }));
    await connectMac(repair.port, saved);
    expect(repair.kinds()[0]).toBe("connector.repair");
  });

  it("sends nothing without settings", async () => {
    const f = fixture({
      ...snapshot(),
      configuration: null,
    } as unknown as WindowSnapshot);
    await connectMac(f.port, typed);
    expect(f.kinds()).toEqual([]);
  });

  it.each([
    ["the helper was not found", "connector.discover-client", saved, false],
    ["its own stop failed", "connector.stop", typed, true],
    ["the key was not saved", "connector.save-and-connect", typed, true],
    ["the start was refused", "connector.start", saved, true],
  ])("ends when %s", async (_case, kind, input, client) => {
    const f = fixture(
      snapshot({ client, runtime: kind === "connector.stop" ? {} : null }),
    );
    f.answers[kind] = { state: "refused" };
    await connectMac(f.port, input);
    expect(f.kinds().at(-1)).toBe(kind);
  });

  it.each(["connector.save-and-connect", "connector.start"])(
    "checks nothing after a cancelled %s",
    async (kind) => {
      const f = fixture();
      f.answers[kind] = { cancelled: true };
      await connectMac(f.port, kind === "connector.start" ? saved : typed);
      expect(f.kinds()).toEqual([kind]);
    },
  );

  it.each([
    ["the helper is still missing", () => snapshot({ client: false })],
    ["the page changed", () => snapshot({ at: { ...destination } })],
    ["the build changed", () => snapshot({ buildId: "next" })],
    ["the computer changed", () => snapshot({ computerId: "d" })],
    ["the owner disconnected", stopSent],
  ])("ends after discovery when %s", async (_case, meanwhile) => {
    const f = fixture(snapshot({ client: false }));
    f.after["connector.discover-client"] = () => f.set(meanwhile());
    await connectMac(f.port, saved);
    expect(f.kinds()).toEqual(["connector.discover-client"]);
  });

  it("checks nothing when the owner disconnected during the start", async () => {
    const f = fixture();
    f.after["connector.start"] = () => f.set(stopSent());
    await connectMac(f.port, saved);
    expect(f.kinds()).toEqual(["connector.start"]);
  });
});
