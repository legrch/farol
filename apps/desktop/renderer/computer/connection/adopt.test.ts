import { describe, expect, it } from "vitest";
import {
  buildId,
  otherBuild,
  op,
  otherOp,
  snapshot,
  answeredResult,
} from "../../../../../tests/renderer/adopt-fixture";
import type { ConnectorSetupReceipt } from "../../../../../src/pkg/product-settings/connector-setup-receipt";
import type { Command } from "../../kit/steps";
import { connectorSetupRefusal, setupUnconfirmed, stop } from "./adopt";

describe("pre-send refusals", () => {
  const save: Command<"connector.save-and-connect"> = {
    kind: "connector.save-and-connect",
    operationId: op,
    buildId,
    tunnelId: "t",
    runtimeKey: "k",
  } as unknown as Command<"connector.save-and-connect">;

  it("refuses a connector setup bound to another build", () => {
    expect(connectorSetupRefusal(save, otherBuild, "i")).toEqual({
      id: "i",
      state: "refused",
      code: "CONNECTOR_SETUP_BINDING_CHANGED",
    });
  });
  it.each([
    ["the bound build", buildId],
    ["no build at all is a different build", null],
  ])("connector setup against %s", (_label, build) =>
    expect(connectorSetupRefusal(save, build, "i") === null).toBe(
      build === buildId,
    ),
  );
});

describe("connector setup", () => {
  const command = {
    kind: "connector.save-and-connect",
    operationId: op,
    buildId,
    tunnelId: "t",
    runtimeKey: "k",
  } as unknown as Command<"connector.save-and-connect">;
  const receipt: ConnectorSetupReceipt = {
    kind: "connector.save-and-connect",
    operationId: op,
    buildId,
    state: "completed",
    stoppedAt: "complete",
    credentials: "saved",
    connection: "connected",
    code: null,
    externalVerification: "not-proven",
  };
  const run = (
    connectorSetup: ConnectorSetupReceipt | undefined,
    before = snapshot(),
    now = snapshot(),
  ) =>
    setupUnconfirmed(command, "i", {
      outcome: answeredResult({ connectorSetup }),
      before,
      now,
    });
  const unknown = {
    id: "i",
    state: "unknown",
    code: "CONFIGURATION_OUTCOME_UNKNOWN",
  };

  it("accepts the receipt of this operation, build and window", () =>
    expect(run(receipt)).toBeNull());
  it("requires a receipt", () => expect(run(undefined)).toEqual(unknown));
  it("rejects another operation's receipt", () =>
    expect(run({ ...receipt, operationId: otherOp })).toEqual(unknown));
  it("rejects a receipt for another build than the command", () =>
    expect(run({ ...receipt, buildId: otherBuild })).toEqual(unknown));
  it("rejects a command and receipt bound to another build than the window", () =>
    expect(run(receipt, snapshot({ buildId: otherBuild }))).toEqual(unknown));
  it("rejects a window that changed build while the reply was in flight", () =>
    expect(run(receipt, snapshot(), snapshot({ buildId: otherBuild }))).toEqual(
      unknown,
    ));
  it("rejects a window that became incompatible", () =>
    expect(
      run(receipt, snapshot(), snapshot({ status: "incompatible" })),
    ).toEqual(unknown));
});

it("a Stop overtakes the starts pending as it is asked, and ends the flow's", () => {
  const start = "settings:connector.start:";
  const asked = snapshot({
    intents: { [start]: { id: start, state: "pending", code: null } },
  });
  const paused = stop({ kind: "connector.stop", resume: true }, "i", asked);
  expect(paused.overtakes).toEqual([start]);
  expect(paused.answered).toBeUndefined();
  const ended = stop({ kind: "connector.stop" }, "i", snapshot());
  expect(ended.overtakes).toEqual([]);
  expect(
    ended.answered?.({ id: "i", state: "refused", code: "X" }, asked),
  ).toBeNull();
});
