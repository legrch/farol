import { published } from "../../../../../tests/fixtures/steps";
import { expect, it } from "vitest";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  buildId,
  readySettings,
} from "../../../../../tests/renderer/setup-fixture";
import { signInStep } from "./step";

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
const page = (state: string) => ({
  signInObservation: { buildId, state, pending: false, binding },
});

it("is done by a current check, and by a finished setup until the page is signed out", () => {
  expect(signInStep(snapshot()).allowed).toBe(true);
  expect(signInStep(snapshot({ setupSignInCheck: null })).state).toBe("stale");
  const finished = readySettings(true);
  finished.setup.journey.dismissed = true;
  expect(signInStep(snapshot(page("unknown"), finished))).toMatchObject({
    allowed: true,
    cause: "Signed in during setup.",
  });
  expect(signInStep(snapshot(page("signed_out"), finished))).toMatchObject({
    state: "missing",
    cause: "ChatGPT is signed out. Choose Sign in, then return here.",
  });
});

it("offers to read a page it cannot read again", () => {
  expect(signInStep(snapshot(page("unknown")))).toMatchObject({
    state: "missing",
    action: { kind: "refresh", label: "Check again" },
  });
});

it("leads a page that was not ready to ChatGPT", () => {
  const result = signInStep(snapshot(), false, [
    refused("settings:chatgpt.verify:", "CHATGPT_ROUTE_UNAVAILABLE"),
  ]);
  expect(result.cause).toContain("The ChatGPT page was not ready.");
  expect(result.action).toEqual({ kind: "chatgpt", label: "Open ChatGPT" });
});
