import { describe, expect, it, vi } from "vitest";
import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";
import { createConnectorStops } from "./stops";

const done = { ok: true } as ProductConfigurationResult;
const failed = (error: string) =>
  ({ ok: false, error }) as ProductConfigurationResult;

const LOST = failed("CONNECTOR_RUNTIME_OUTCOME_UNKNOWN");

function setup() {
  type Core = {
    backendAvailable: boolean;
    connection?: {
      seen: { sequence: string; earlierClient?: "closing" | "open" | "closed" };
    };
  };
  let core: Core = { backendAvailable: true };
  const stops = createConnectorStops(
    (kind) => /^(computer|host)\./.test(kind),
    () => core,
  );
  const command = (value: string | object) =>
    typeof value === "string" ? { kind: value } : value;
  const ask = (value: string | object, result: ProductConfigurationResult) =>
    stops.around(command(value), async () => result);
  /** The engine ends under the command, and another one takes its place. */
  const lose = (value: string | object, when?: Promise<void>) =>
    stops.around(command(value), async () => {
      await when;
      core.backendAvailable = false;
      core = { backendAvailable: true };
      return LOST;
    });
  /** The state Go shows of the client of an earlier run. */
  const shows = (earlierClient: "closing" | "closed") => {
    const sequence = String(Number(core.connection?.seen.sequence ?? "0") + 1);
    core.connection = { seen: { sequence, earlierClient } };
    stops.look();
  };
  return { ...stops, ask, lose, shows };
}

it.each([
  "connector.stop",
  "connector.configure",
  "connector.save-and-connect",
  "computer.remove-workspace",
])(
  "has no answer to %s while it is asked and where it was lost",
  async (kind) => {
    const s = setup();
    let answer!: (result: ProductConfigurationResult) => void;
    const asked = s.around({ kind }, () => new Promise((r) => (answer = r)));
    expect(s.answered()).toBe(false);
    answer(done);
    expect(await asked).toBe(done);
    expect(s.answered()).toBe(true);
    await s.lose(kind);
    expect(s.answered()).toBe(false);
    // Whatever else is done, only the same or what the owner says of the
    // connector ends it.
    await s.ask("general.update", done);
    await s.ask("computer.rename", done);
    expect(s.answered()).toBe(false);
    await s.ask("connector.start", failed("CONNECTOR_START_FAILED"));
    expect(s.answered()).toBe(false);
    await s.ask("connector.start", done);
    expect(s.answered()).toBe(true);
  },
);

it("leaves a change of unknown outcome to the engine that answered it", async () => {
  const s = setup();
  await s.ask("computer.rename", failed("SETTINGS_WRITE_FAILED"));
  expect(s.answered()).toBe(true);
  await expect(s.ended()).resolves.toBeUndefined();
  expect(s.launch(true)).toEqual({ successor: true });
  // His Stop is wanted all the same.
  await s.ask("connector.stop", LOST);
  expect(s.answered()).toBe(false);
});

it("ends a change whose engine was lost with the same one done", async () => {
  const s = setup();
  await s.lose("computer.rename");
  await s.ask("computer.remove-workspace", done);
  expect(s.answered()).toBe(false);
  await s.ask("computer.rename", done);
  expect(s.answered()).toBe(true);
  // It ends no Stop of the owner.
  await s.lose("connector.stop");
  await s.ask("computer.rename", done);
  expect(s.answered()).toBe(false);
});

it("ends a lost change of one folder with none of another", async () => {
  const s = setup();
  const remove = (workspaceId: string) => ({
    kind: "computer.remove-workspace",
    workspaceId,
  });
  await s.lose(remove("a"));
  await s.ask(remove("b"), done);
  expect(s.answered()).toBe(false);
  await s.ask(remove("a"), done);
  expect(s.answered()).toBe(true);
});

it.each(["connector.stop", "computer.rename"])(
  "keeps %s that is lost after a later command was done",
  async (kind) => {
    const s = setup();
    let lost!: () => void;
    const asked = s.lose(kind, new Promise((r) => (lost = r)));
    await s.ask("connector.stop", done);
    expect(s.answered()).toBe(true);
    lost();
    await asked;
    expect(s.answered()).toBe(false);
  },
);

it("keeps a refused Stop, and forgets a refused change", async () => {
  const s = setup();
  await s.ask("computer.rename", failed("AUTHORITY_CHANGE_IN_PROGRESS"));
  expect(s.answered()).toBe(true);
  await s.ask("connector.stop", failed("AUTHORITY_CHANGE_IN_PROGRESS"));
  expect(s.answered()).toBe(false);
  await s.ask("connector.stop", done);
  expect(s.answered()).toBe(true);
});

it("gives the connector to the next core only where it ran and nothing stopped it", async () => {
  const s = setup();
  expect(s.launch(true)).toEqual({ successor: true });
  expect(s.launch(false)).toEqual({});
  await s.ask("connector.stop", failed("CONNECTOR_STOP_UNCONFIRMED"));
  // Go must not start it at a later look either.
  expect(s.launch(true)).toEqual({ previousRunClean: false });
});

describe("a Stop without an answer", () => {
  it("is asked of the next core as a Stop of its own", async () => {
    const s = setup();
    const stop = vi.fn(async () => ({ status: "done" as const }));
    await s.settle(stop);
    expect(stop).not.toHaveBeenCalled();
    await s.ask("connector.stop", LOST);
    // What it took away is not asked again: only the connection is stopped.
    await s.lose("computer.remove-workspace");
    await s.settle(stop);
    expect(stop).toHaveBeenCalledOnce();
    expect(s.answered()).toBe(true);
    await expect(s.ended()).resolves.toBeUndefined();
  });

  it.each([
    ["was not done", { status: "unknown", code: "CONNECTOR_STOP_UNCONFIRMED" }],
    ["was lost too", { status: "unknown" }],
    ["did not leave", { status: "refused", code: "SETTINGS_UNAVAILABLE" }],
  ] as const)("stays one where the new Stop %s", async (_name, answer) => {
    const s = setup();
    await s.ask("connector.stop", LOST);
    await s.settle(async () => answer);
    expect(s.answered()).toBe(false);
    await expect(s.ended()).rejects.toThrow("CONNECTOR_STOP_UNCONFIRMED");
  });

  // Go stopped what ran, and nothing is resumed over settings it calls unknown.
  it("ends with a Stop over settings of unknown outcome", async () => {
    const s = setup();
    await s.ask("connector.stop", LOST);
    await s.settle(async () => ({
      status: "unknown",
      code: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    }));
    expect(s.answered()).toBe(true);
  });

  it("is not ended by an answer to a Stop before it", async () => {
    const s = setup();
    await s.ask("connector.stop", LOST);
    let answer!: (value: { status: "done" }) => void;
    const settled = s.settle(() => new Promise((r) => (answer = r)));
    await s.ask("connector.stop", LOST);
    answer({ status: "done" });
    await settled;
    expect(s.answered()).toBe(false);
  });

  it("may be one of the run before, where that did not end cleanly", () => {
    const s = setup();
    s.previousRun(true);
    expect(s.answered()).toBe(true);
    s.previousRun(false);
    expect(s.answered()).toBe(false);
  });

  it("is waited for by Quit while it is asked", async () => {
    const s = setup();
    let answer!: (result: ProductConfigurationResult) => void;
    const asked = s.around(
      { kind: "connector.stop" },
      () => new Promise((r) => (answer = r)),
    );
    const ended = vi.fn();
    const waiting = s.ended().then(ended);
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(ended).not.toHaveBeenCalled();
    answer(done);
    await asked;
    await waiting;
    expect(ended).toHaveBeenCalledOnce();
  });
});

it("does not take an earlier start's answer for one to a later Stop", async () => {
  const s = setup();
  let started!: (result: ProductConfigurationResult) => void;
  const start = s.around(
    { kind: "connector.start" },
    () => new Promise((r) => (started = r)),
  );
  await s.ask("connector.stop", failed("CONNECTOR_STOP_UNCONFIRMED"));
  started(done);
  await start;
  expect(s.answered()).toBe(false);
});

it("leaves what is no command to its reader", async () => {
  const s = setup();
  expect(await s.around(null, async () => failed("X"))).toEqual(failed("X"));
  expect(s.answered()).toBe(true);
});

const ENDING = "CONNECTOR_EARLIER_CLIENT_ENDING";

describe("a Stop that waits for an earlier client", () => {
  it.each(["the owner's", "a renewed"])(
    "is done, %s, once Go shows that it is gone",
    async (whose) => {
      const s = setup();
      await s.ask("connector.stop", failed(ENDING));
      if (whose === "a renewed")
        await s.settle(async () => ({ status: "unknown", code: ENDING }));
      s.shows("closing");
      expect(s.answered()).toBe(false);
      s.shows("closed");
      expect(s.answered()).toBe(true);
      await expect(s.ended()).resolves.toBeUndefined();
    },
  );

  it("is not done by what was shown before its answer", async () => {
    const s = setup();
    // The client that a Stop before it waited for.
    s.shows("closed");
    await s.ask("connector.stop", failed(ENDING));
    s.look();
    expect(s.answered()).toBe(false);
    s.shows("closed");
    expect(s.answered()).toBe(true);
  });

  it("is not done by what another engine shows, nor by another refusal", async () => {
    const s = setup();
    await s.ask("connector.stop", failed(ENDING));
    // Its engine is lost, and the change with it stays open too.
    await s.lose("computer.rename");
    s.shows("closed");
    expect(s.answered()).toBe(false);
    const other = setup();
    await other.ask("connector.stop", failed("CONNECTOR_STOP_UNCONFIRMED"));
    other.shows("closed");
    expect(other.answered()).toBe(false);
  });
});

it("asks for no Stop anew while the owner's own is still asked", async () => {
  const s = setup();
  let answer!: (result: ProductConfigurationResult) => void;
  const asked = s.around(
    { kind: "connector.stop" },
    () => new Promise((r) => (answer = r)),
  );
  const stop = vi.fn(async () => ({ status: "done" as const }));
  await s.settle(stop);
  expect(stop).not.toHaveBeenCalled();
  expect(s.answered()).toBe(false);
  answer(failed("CONNECTOR_STOP_UNCONFIRMED"));
  await asked;
  await s.settle(stop);
  expect(stop).toHaveBeenCalledOnce();
  expect(s.answered()).toBe(true);
});

describe("the folder flow's own commands", () => {
  const stop = { kind: "connector.stop", resume: true };
  const start = { kind: "connector.start", resume: true };

  it("settle no Stop of the owner", async () => {
    const s = setup();
    await s.ask("connector.stop", failed("SETTINGS_UNAVAILABLE"));
    await s.ask(stop, done);
    await s.ask(start, done);
    expect(s.answered()).toBe(false);
    await s.ask("connector.start", done);
    expect(s.answered()).toBe(true);
  });

  it("settle a change before them by the Stop alone", async () => {
    const s = setup();
    await s.lose("computer.rename");
    await s.ask(start, done);
    expect(s.answered()).toBe(false);
    await s.ask(stop, done);
    expect(s.answered()).toBe(true);
  });

  it.each([
    ["refused", failed("AUTHORITY_STOP_UNFINISHED")],
    ["unknown", failed("CONNECTOR_STOP_UNCONFIRMED")],
    [
      "waiting for an earlier client",
      failed("CONNECTOR_EARLIER_CLIENT_ENDING"),
    ],
  ])("are never asked anew as the owner's: %s", async (_name, answer) => {
    const s = setup();
    await s.ask(stop, answer);
    const renewed = vi.fn(async () => ({ status: "done" as const, code: "" }));
    await s.settle(renewed);
    expect(renewed).not.toHaveBeenCalled();
    await expect(s.ended()).resolves.toBeUndefined();
  });

  it("are not asked anew where the engine was lost, nor hold up Quit", async () => {
    const s = setup();
    await s.lose(stop);
    const renewed = vi.fn(async () => ({ status: "done" as const, code: "" }));
    await s.settle(renewed);
    expect(renewed).not.toHaveBeenCalled();
    await expect(s.ended()).resolves.toBeUndefined();
    expect(s.launch(true)).toEqual({ successor: true });
  });
});
