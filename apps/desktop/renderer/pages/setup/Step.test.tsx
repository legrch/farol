import { expect, it } from "vitest";
import {
  mount,
  readySettings,
} from "../../../../../tests/renderer/setup-fixture";

it("renders the page for the selected setup step", async () => {
  const h = await mount({ step: "connection" });
  const heading = () => h.host.querySelector("h3")?.textContent;
  expect(heading()).toBe("1. Create a tunnel and a key");
  await h.navigate("signin");
  expect(
    h.host.querySelector('section[aria-label="ChatGPT sign-in"]'),
  ).toBeTruthy();
  await h.navigate("attachment");
  expect(heading()).toBe("1. Add your app in ChatGPT");
});

it("says the gate's result under every step but the last, which says its own", async () => {
  const h = await mount({ step: "folders", value: readySettings() });
  const said = () => h.host.querySelector("#setup-gate-cause")?.textContent;
  expect(said()).toBe(
    "All listed workspaces passed their access checks. You can continue.",
  );
  await h.navigate("attachment");
  expect(said()).toBeUndefined();
});
