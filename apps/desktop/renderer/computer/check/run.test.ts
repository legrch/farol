import { describe, expect, it, vi } from "vitest";
import type { ProductConfigurationCommand } from "../../../../../src/pkg/product-settings/contract";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { runTest, type RunPort, type Separate } from "./run";

const ordinary: Separate = { expected: null, binding: null, available: false };
const separate: Separate = {
  expected: {} as NonNullable<Separate["expected"]>,
  binding: "scope",
  available: true,
};
const app = {
  name: "Farol",
  tunnelId: "synthetic-tunnel",
  connectorGeneration: 1,
};
const destination = { area: "setup", setupStep: "attachment" };
const readiness = { verified: null, outcomeUnknown: false };

function snapshot({
  chosen = app as typeof app | null,
  tunnelId = "synthetic-tunnel" as string | null,
  generation = 1,
  intents = {} as Record<string, Intent>,
  ...rest
} = {}): WindowSnapshot {
  return {
    status: "current",
    runtime: "ready",
    buildId: "build",
    destination,
    evidence: null,
    activity: [],
    update: { phase: "idle" },
    intents,
    configuration: {
      status: "ready",
      settings: {
        computer: { computerId: "c", generation: 1, workspaces: [] },
        setup: {
          journey: { dismissed: true },
          chatgpt: readiness,
          computer: readiness,
          connect: readiness,
          hosts: readiness,
          verify: readiness,
        },
        connectors: {
          secureMcp: {
            tunnelId,
            generation,
            runtime: null,
            challenge: null,
            attachment: null,
            lastVerifiedAttachment: null,
            chatgptApp: chosen,
          },
        },
      },
    },
    ...rest,
  } as unknown as WindowSnapshot;
}

const pendingIntent = (kind: string) => ({
  [`settings:${kind}:`]: {
    id: `settings:${kind}:`,
    state: "pending" as const,
    code: null,
  },
});

function fixture(first = snapshot()) {
  let current = first;
  const log: string[] = [];
  const answers: Partial<Record<string, Partial<Intent>>> = {};
  const after: Partial<Record<string, () => void>> = {};
  const commands: ProductConfigurationCommand[] = [];
  const port: RunPort = {
    busy: { current: false },
    snapshot: () => current,
    run: vi.fn(async (command: ProductConfigurationCommand) => {
      commands.push(command);
      log.push(command.kind);
      after[command.kind]?.();
      return {
        id: command.kind,
        state: "applied",
        code: null,
        ...answers[command.kind],
      } as Intent;
    }),
    navigate: vi.fn(() => void log.push("navigate")),
    checking: (value) => void log.push(`checking ${value}`),
    asked: {
      mark: (binding) => void log.push(`mark ${binding}`),
      withdraw: (binding) => void log.push(`withdraw ${binding}`),
    },
    changed: () => void log.push("changed"),
  };
  return {
    port,
    log,
    answers,
    after,
    commands,
    set: (next: WindowSnapshot) => {
      current = next;
    },
  };
}
const shown = {
  appName: "Farol",
  nameValid: true,
  nameChanged: false,
  dismissed: true,
  separate: ordinary,
};

describe("the test of the ChatGPT app", () => {
  it("sends the ordinary test and lets go", async () => {
    const f = fixture();
    await runTest(f.port, shown);
    expect(f.log).toEqual([
      "checking true",
      "connector.verify-app",
      "checking false",
    ]);
    expect(f.port.busy.current).toBe(false);
  });

  it.each([
    ["another test runs", {}, true],
    ["the name is not valid", { nameValid: false }, false],
    [
      "Setup is unfinished and nothing admits a test",
      { dismissed: false },
      false,
    ],
    ["the name of a finished Setup was edited", { nameChanged: true }, false],
  ])("does nothing when %s", async (_case, change, busy) => {
    const f = fixture();
    f.port.busy.current = busy;
    await runTest(f.port, { ...shown, ...change });
    expect(f.log).toEqual([]);
    expect(f.port.busy.current).toBe(busy);
  });

  it.each([
    ["the settings cannot be read", { configuration: null }],
    ["there is no tunnel", undefined],
  ])("stops before any command when %s", async (_case, change) => {
    const f = fixture(
      change
        ? ({ ...snapshot(), ...change } as unknown as WindowSnapshot)
        : snapshot({ tunnelId: null }),
    );
    await runTest(f.port, shown);
    expect(f.log).toEqual(["checking true", "checking false"]);
    expect(f.port.busy.current).toBe(false);
  });

  it.each([
    ["no app is chosen", null],
    ["another name is saved", { ...app, name: "Other" }],
    ["the app is of another tunnel", { ...app, tunnelId: "earlier" }],
    ["the app is of an earlier connector", { ...app, connectorGeneration: 0 }],
  ])("saves the name first when %s", async (_case, chosen) => {
    const f = fixture(snapshot({ chosen }));
    await runTest(f.port, shown);
    expect(f.commands).toEqual([
      { kind: "connector.select-chatgpt-app", ...app, name: "Farol" },
      { kind: "connector.verify-app" },
    ]);
  });

  it("sends no test after a name that was not saved", async () => {
    const f = fixture(snapshot({ chosen: null }));
    f.answers["connector.select-chatgpt-app"] = { state: "refused" };
    await runTest(f.port, shown);
    expect(f.commands.map((c) => c.kind)).toEqual([
      "connector.select-chatgpt-app",
    ]);
    expect(f.port.busy.current).toBe(false);
  });

  it.each([
    ["the page", { destination: { ...destination } }],
    ["the build", { buildId: "next" }],
    ["the settings", { configuration: null }],
    ["the connector", { generation: 2 }],
    ["the tunnel", { tunnelId: "another" }],
  ])("sends no test when %s changed meanwhile", async (_case, change) => {
    const before = snapshot({ chosen: null });
    const f = fixture(before);
    f.after["connector.select-chatgpt-app"] = () =>
      f.set(
        "generation" in change || "tunnelId" in change
          ? snapshot(change)
          : ({ ...before, ...change } as unknown as WindowSnapshot),
      );
    await runTest(f.port, shown);
    expect(f.commands.map((c) => c.kind)).toEqual([
      "connector.select-chatgpt-app",
    ]);
    expect(f.port.busy.current).toBe(false);
  });

  it("navigates once the command is seen pending, before its end", async () => {
    const f = fixture();
    f.after["connector.verify-app"] = () =>
      f.set(snapshot({ intents: pendingIntent("connector.verify-app") }));
    await runTest(f.port, shown);
    expect(f.log).toEqual([
      "checking true",
      "connector.verify-app",
      "navigate",
      "checking false",
    ]);
    expect(f.port.navigate).toHaveBeenCalledExactlyOnceWith({
      area: "chatgpt",
      taskId: "",
      connectionCheckReturn: true,
    });
  });

  it("marks the separate test as asked before it is sent", async () => {
    const f = fixture();
    await runTest(f.port, { ...shown, separate });
    expect(f.log).toEqual([
      "mark scope",
      "changed",
      "checking true",
      "connector.verify-separate-app",
      "checking false",
    ]);
  });

  it("gives the separate test back only when its confirmation was cancelled", async () => {
    const f = fixture();
    f.answers["connector.verify-separate-app"] = { cancelled: true };
    await runTest(f.port, { ...shown, separate });
    expect(f.log.slice(-3)).toEqual([
      "withdraw scope",
      "changed",
      "checking false",
    ]);

    const unknown = fixture();
    unknown.answers["connector.verify-separate-app"] = { state: "unknown" };
    await runTest(unknown.port, { ...shown, separate });
    expect(unknown.log).not.toContain("withdraw scope");
    expect(unknown.commands).toHaveLength(1);
  });

  it("lets go when the bridge fails", async () => {
    const f = fixture();
    f.after["connector.verify-app"] = () => {
      throw new Error("bridge");
    };
    await expect(runTest(f.port, shown)).rejects.toThrow("bridge");
    expect(f.port.busy.current).toBe(false);
    expect(f.log.at(-1)).toBe("checking false");
  });
});
