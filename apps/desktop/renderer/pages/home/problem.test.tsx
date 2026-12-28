import { afterEach, expect, it } from "vitest";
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

it.each(["stale", "unavailable"] as const)(
  "does not claim working from %s records",
  async (status) => {
    const h = await mount({ ...working(), status });
    expect(h.host.textContent).toContain(
      "Setup complete · connection needs attention",
    );
    expect(h.host.querySelector(".home-status-card h2")?.textContent).not.toBe(
      "Connected",
    );
  },
);
it("names a refused workspace check as a workspace problem, not a connection problem", async () => {
  const value = working();
  const id = `settings:computer.verify-workspace:${
    (value.configuration as { settings: ReturnType<typeof readySettings> })
      .settings.computer.workspaces[0]!.workspaceId
  }`;
  const h = await mount({
    ...value,
    status: "stale",
    intents: { [id]: { id, state: "refused", code: "WORKSPACE_PATH_REFUSED" } },
  });
  expect(h.host.textContent).toContain(
    "Setup complete · workspace needs attention",
  );
  expect(
    h.host.querySelector(".home-health-warning")?.getAttribute("aria-label"),
  ).toBe("Workspace needs attention");
  expect(h.host.textContent).not.toContain("connection needs attention");
});
it("says that settings were never made instead of asking to review saved ones", async () => {
  const h = await mount({
    configuration: { status: "error", error: "SETTINGS_NOT_CREATED" },
  });
  expect(h.host.textContent).toContain(
    "Setup needs the Farol engine. Settings haven't been created yet.",
  );
  expect(h.host.textContent).not.toContain("saved configuration");
});
it("shows a configuration error without presenting it as unfinished setup", async () => {
  const h = await mount({
    configuration: { status: "error", error: "CONFIG_RENAME_REQUIRED" },
  });
  expect(h.host.textContent).toContain("Setup evidence is unavailable");
  expect(h.host.textContent).not.toContain("Finish setup");
  await h.click("Review setup");
  expect(h.c.getSnapshot().destination).toMatchObject({
    area: "setup",
    setupStep: "connection",
  });
});
