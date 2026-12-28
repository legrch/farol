import { act } from "react";
import { expect, it } from "vitest";
import { mount } from "../../../../../tests/renderer/setup-fixture";

it("marks the open step and opens any other", async () => {
  const h = await mount({ step: "folders" });
  const steps = () => [
    ...h.host.querySelectorAll<HTMLButtonElement>(".setup-progress-step"),
  ];
  const current = () =>
    steps().find((step) => step.getAttribute("aria-current") === "step");
  expect(steps()).toHaveLength(5);
  expect(current()?.getAttribute("aria-label")).toBe("2. Workspaces");
  await act(async () => steps()[0]!.click());
  expect(current()?.textContent).toBe("Overview");
});
