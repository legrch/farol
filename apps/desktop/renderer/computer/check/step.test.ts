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
    update: { phase: "idle" },
    intents: {},
    connectionRuntime: "running",
    signInObservation: {
      buildId,
      state: "authenticated",
      pending: false,
      binding,
    },
    setupSignInCheck: { buildId, binding },
    configuration: { status: "ready", settings: value },
    ...change,
  }) as unknown as WindowSnapshot;
const refused = (id: string, code: string): Intent => ({
  id,
  state: "refused",
  code,
});

it("is done by a confirmed app over a running connection", () => {
  expect(attachmentStep(snapshot()).allowed).toBe(true);
  expect(attachmentStep(snapshot({}, readySettings())).state).toBe("missing");
  expect(
    attachmentStep(snapshot({ connectionRuntime: "stopped" })).allowed,
  ).toBe(false);
});

it("is not held by an earlier test that the confirmation answers", () => {
  const lost: Intent = {
    id: "settings:connector.verify-app:",
    state: "unknown",
    code: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
  };
  expect(
    attachmentStep(snapshot({ intents: { [lost.id]: lost } })).allowed,
  ).toBe(true);
  expect(
    attachmentStep(snapshot({ intents: { [lost.id]: lost } }, readySettings()))
      .state,
  ).toBe("unknown");
});

it("says why a test was not sent", () => {
  const result = attachmentStep(snapshot(), false, [
    refused("settings:connector.verify-app:", "CHATGPT_SIGN_IN_REQUIRED"),
  ]);
  expect(result.cause).toContain("ChatGPT is signed out. Nothing was sent.");
  expect(result.action?.kind).toBe("chatgpt");
});
