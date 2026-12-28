import { afterEach, expect, it } from "vitest";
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

it("shows a saved fresh session with limited tools without claiming all tools work", async () => {
  const h = await mount({ ...working(), independentSession: true });
  expect(h.host.textContent).toContain("New session · tools limited");
  expect(h.host.textContent).toContain("File changes and commands are paused");
  expect(h.host.querySelector(".home-status-card h2")?.textContent).not.toBe(
    "Connected",
  );
  expect(h.host.querySelector(".home-setup-card")).toBeNull();
});
