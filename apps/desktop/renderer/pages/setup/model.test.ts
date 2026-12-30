import { expect, it } from "vitest";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  buildId,
  published,
  readySettings,
} from "../../../../../tests/renderer/setup-fixture";
import { setupPage } from "./model";

const binding = { documentGeneration: 1, sequence: 1 };
const page = (
  setupStep: string,
  change = {},
  settings = readySettings(true),
  inputsChanged = false,
) =>
  setupPage(
    {
      status: "current",
      runtime: "ready",
      buildId,
      destination: { area: "setup", setupStep },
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
      configuration: published(settings),
      ...change,
    } as unknown as WindowSnapshot,
    inputsChanged,
    [],
  );
const finished = () => {
  const settings = readySettings(true);
  settings.setup.journey.dismissed = true;
  return settings;
};

it("leads from the overview to the first step that is not done", () => {
  const { title, overview, footer } = page("overview", {}, readySettings());
  expect(title).toBe("Your setup");
  expect(footer).toBeNull();
  expect(overview).toMatchObject({
    heading: "3 of 4 steps ready",
    start: { step: "attachment", label: "Continue setup" },
  });
  expect(overview!.rows[3]).toMatchObject({
    said: "Add your app and confirm the connection",
    offers: "Set up",
  });
});

it("sums up nothing while the engine is down", () => {
  const down = page("overview", { engine: "stopped" });
  expect(down.overview).toBeNull();
  expect(down.description).toBeNull();
});

it("says a connection that lost its transport over the step that passed", () => {
  const lost = page("overview", {
    connectionStatus: { state: "action_required" },
  });
  expect(lost.entries[2]!.state).toBe("unavailable");
  expect(lost.overview!.rows[2]).toMatchObject({
    said: "Connection needs attention",
    offers: "Review",
  });
});

it("says of a finished setup only that the page is signed out", () => {
  const signInObservation = {
    buildId,
    state: "signed_out",
    pending: false,
    binding,
  };
  const { overview } = page("overview", { signInObservation }, finished());
  expect(overview!.start).toBeNull();
  expect(overview!.rows.map((row) => row.offers)).toEqual([
    "Sign in",
    "Completed",
    "Completed",
    "Completed",
  ]);
});

it("dims the way on until the step passes, and says what holds it", () => {
  expect(page("connection").footer).toMatchObject({
    previous: "folders",
    dimmed: false,
    describedBy: undefined,
    label: "Continue",
  });
  expect(
    page("connection", {}, readySettings(true), true).footer,
  ).toMatchObject({ dimmed: true, describedBy: "setup-gate-cause" });
  expect(page("folders", {}, readySettings(true), true).footer!.dimmed).toBe(
    false,
  );
  expect(page("connection", { engine: "stopped" }).footer).toMatchObject({
    dimmed: false,
  });
});

it("gives the last step's place to its test until setup can end", () => {
  expect(page("attachment", {}, readySettings()).footer!.testAction).toBe(true);
  expect(page("attachment").footer).toMatchObject({
    testAction: false,
    label: "Start using Farol",
  });
  expect(page("attachment", {}, finished()).footer!.testAction).toBe(true);
  expect(page("connection", {}, finished()).footer!.label).toBe("Next");
});

it("dims the last button of a ready list that may not finish yet", () => {
  const held = page("attachment", { setupInputsChanged: true });
  expect(held.footer).toMatchObject({ testAction: false, dimmed: true });
});
