import { afterEach, expect, it } from "vitest";
import { act } from "react";
import {
  event,
  mount,
  unmount,
  working,
} from "../../../../../tests/renderer/home-fixture";

// DOM + scripted evidence only; no live connection, account or filesystem.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
afterEach(unmount);

it("working Home has one status card, newest three events, and no empty attention section", async () => {
  const h = await mount({
    ...working(),
    activity: [
      event("old", 1),
      event("middle", 4),
      event("new", 7),
      event("last", 10),
    ],
  });
  expect(h.host.querySelector(".home-status-card h2")?.textContent).toBe(
    "Connected",
  );
  expect(h.host.textContent).toContain(
    "ChatGPT can reach this Mac · 1 workspace",
  );
  expect(h.host.querySelector(".home-attention")).toBeNull();
  expect(h.host.querySelector(".home-setup-card")).toBeNull();
  expect(
    [...h.host.querySelectorAll(".home-row-label")].map((e) => e.textContent),
  ).toEqual(["Event last", "Event new", "Event middle"]);
  expect(h.f.api.configure).not.toHaveBeenCalled();
  await h.click("Show all");
  expect(h.c.getSnapshot().destination.area).toBe("activity");
});
it("opens the exact recent event in Activity without a command", async () => {
  const h = await mount({ ...working(), activity: [event("event-1", 1)] });
  await act(async () =>
    h.host.querySelector<HTMLButtonElement>(".home-row")!.click(),
  );
  expect(h.c.getSnapshot().destination).toMatchObject({
    area: "activity",
    activityId: "event-1",
  });
  expect(h.f.api.configure).not.toHaveBeenCalled();
});
