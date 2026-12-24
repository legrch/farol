import { expect, it } from "vitest";
import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";
import { createConnectorStops } from "./stops";

const done = { ok: true } as ProductConfigurationResult;
const failed = (error: string) =>
  ({ ok: false, error }) as ProductConfigurationResult;

function setup() {
  const stops = createConnectorStops((kind) => kind.startsWith("computer."));
  const ask = (kind: string, result: ProductConfigurationResult) =>
    stops.around({ kind }, async () => result);
  return { ...stops, ask };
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
    await s.ask(kind, failed("CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"));
    expect(s.answered()).toBe(false);
    // Whatever else is done, only what the owner says of the connector ends it.
    await s.ask("general.update", done);
    await s.ask("computer.rename", done);
    expect(s.answered()).toBe(false);
    await s.ask("connector.start", failed("CONNECTOR_START_FAILED"));
    expect(s.answered()).toBe(false);
    await s.ask("connector.start", done);
    expect(s.answered()).toBe(true);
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
  expect(s.launch(true)).toEqual({});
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
