import { published } from "../../../../../tests/fixtures/steps";
import { expect, it } from "vitest";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  buildId,
  readySettings,
} from "../../../../../tests/renderer/setup-fixture";
import { connectionStep } from "./step";

const binding = { documentGeneration: 1, sequence: 1 };
const snapshot = (change = {}, value = readySettings(true)) =>
  ({
    status: "current",
    runtime: "ready",
    buildId,
    activity: [],

    intents: {},
    connectionRuntime: "running",
    signInObservation: {
      buildId,
      state: "authenticated",
      pending: false,
      binding,
    },
    setupSignInCheck: { buildId, binding },
    configuration: published(value),
    ...change,
  }) as unknown as WindowSnapshot;
const refused = (id: string, code: string): Intent => ({
  id,
  state: "refused",
  code,
});

it("is done only while the connection runs", () => {
  expect(connectionStep(snapshot()).allowed).toBe(true);
  expect(connectionStep(snapshot(), true).state).toBe("stale");
  expect(connectionStep(snapshot({ connectionRuntime: "stopped" })).cause).toBe(
    "Not connected. Choose Connect.",
  );
  expect(
    connectionStep(snapshot({ connectionRuntime: "resuming" })),
  ).toMatchObject({ state: "pending", cause: "Farol is connecting again." });
});

it("leads a connection that the server turns away to its tunnel", () => {
  expect(
    connectionStep(
      snapshot({ connectionStatus: { state: "action_required" } }),
    ),
  ).toMatchObject({
    state: "refused",
    action: { label: "Open OpenAI Tunnels", destination: "tunnels" },
  });
});

it("asks for the key again over a key change that did not finish", () => {
  const fenced = readySettings();
  fenced.setup.connect.outcomeUnknown = true;
  Object.assign(fenced.connectors.secureMcp, {
    runtime: null,
    challenge: null,
  });
  const key = refused("settings:connector.save-and-connect:", "OTHER");
  expect(connectionStep(snapshot({}, fenced), false, [key])).toMatchObject({
    state: "unknown",
    cause:
      "Farol did not take the last key. Enter the key again to connect this Mac.",
    action: null,
    failures: [`${key.id}#0`],
  });
});
