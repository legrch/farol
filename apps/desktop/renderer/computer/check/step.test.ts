import { published } from "../../../../../tests/fixtures/steps";
import { expect, it } from "vitest";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  buildId,
  readySettings,
} from "../../../../../tests/renderer/setup-fixture";
import { attachmentStep } from "./step";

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

it("is done by a confirmed app over a running connection", () => {
  expect(attachmentStep(snapshot()).allowed).toBe(true);
  expect(attachmentStep(snapshot({}, readySettings())).state).toBe("missing");
  expect(
    attachmentStep(snapshot({ connectionRuntime: "stopped" })).allowed,
  ).toBe(false);
});

it("holds over another runtime, and not over a changed key", () => {
  const restarted = readySettings(true);
  restarted.connectors.secureMcp.runtime!.runtimeGeneration = "e".repeat(64);
  expect(attachmentStep(snapshot({}, restarted)).allowed).toBe(true);
  const changed = readySettings(true);
  changed.connectors.secureMcp.confirmed!.connectorGeneration += 1;
  expect(attachmentStep(snapshot({}, changed)).state).toBe("stale");
});

it("says why the app's name was not saved", () => {
  const refused: Intent = {
    id: "settings:connector.select-chatgpt-app:",
    state: "refused",
    code: null,
  };
  const result = attachmentStep(snapshot({}, readySettings()), false, [
    refused,
  ]);
  expect(result.state).toBe("refused");
  expect(result.cause).toContain("The app name was not saved.");
});
