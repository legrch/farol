import { published } from "../../../../../tests/fixtures/steps";
import { afterEach, expect, it } from "vitest";
import { settings } from "../../../../../tests/renderer/fixture";
import { readySettings } from "../../../../../tests/renderer/setup-fixture";
import {
  mount,
  unmount,
  working,
} from "../../../../../tests/renderer/home-fixture";

// DOM + scripted evidence only; no live connection, account or filesystem.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
afterEach(unmount);

it("shows only Finish setup and the four truthful steps when unfinished", async () => {
  const h = await mount();
  expect(h.host.querySelectorAll("section")).toHaveLength(1);
  expect(h.host.querySelectorAll(".home-setup-steps li")).toHaveLength(4);
  expect(h.host.querySelector('[aria-current="step"]')?.textContent).toContain(
    "Sign in to ChatGPT",
  );
  expect(h.host.textContent).not.toMatch(
    /Connection settings|Manage access|Check sign-in|Recent activity|Current work|Computer access|tunnel client|observation/,
  );
  expect(h.f.api.configure).not.toHaveBeenCalled();
  expect(h.f.api.task).not.toHaveBeenCalled();
  await h.click("Continue setup");
  expect(h.c.getSnapshot().destination).toMatchObject({
    area: "setup",
    setupStep: "signin",
  });
});
it("marks done/current/pending steps and continues at the first unfinished step", async () => {
  const value = working();
  const settings = readySettings(true);
  settings.connectors.secureMcp.runtime = null;
  settings.connectors.secureMcp.confirmed = null;
  const h = await mount({
    ...value,
    configuration: published(settings),
  });
  expect(h.host.querySelectorAll('[data-state="done"]')).toHaveLength(2);
  expect(h.host.querySelector('[aria-current="step"]')?.textContent).toContain(
    "Connect this Mac",
  );
  expect(h.host.querySelectorAll('[data-state="pending"]')).toHaveLength(1);
  await h.click("Continue setup");
  expect(h.c.getSnapshot().destination.setupStep).toBe("connection");
});
it("keeps Finish setup when all four checks pass without persisted completion", async () => {
  const value = working();
  const settings = readySettings(true);
  const h = await mount({
    ...value,
    configuration: published(settings),
  });
  expect(h.c.getSnapshot().destination).toMatchObject({
    area: "setup",
    setupStep: "overview",
  });
  expect(h.host.querySelectorAll('[data-state="done"]')).toHaveLength(4);
  expect(h.host.textContent).toContain("Finish setup");
  expect(h.host.querySelector(".home-status-card h2")?.textContent).not.toBe(
    "Connected",
  );
  expect(h.f.api.configure).not.toHaveBeenCalled();
  await h.click("Continue setup");
  expect(h.c.getSnapshot().destination.setupStep).toBe("attachment");
  expect(h.f.api.configure).not.toHaveBeenCalled();
});
it("missing configuration cannot become a fabricated zero-workspace success", async () => {
  const h = await mount({
    ...working(),
    configuration: published(settings()),
  });
  expect(h.host.textContent).toContain("Finish setup");
  expect(h.host.textContent).not.toContain("0 workspaces · checked");
});
