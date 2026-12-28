import { act } from "react";
import { expect, it, vi } from "vitest";
import { mount } from "../../../../../tests/renderer/setup-fixture";

it("describes each step by its state and its status, and opens it", async () => {
  const h = await mount();
  const row = h.host.querySelector<HTMLButtonElement>(".setup-overview-step")!;
  for (const id of row.getAttribute("aria-describedby")!.split(" "))
    expect(h.host.querySelector(`#${id}`)?.textContent).toBeTruthy();
  await act(async () => row.click());
  expect(h.c.getSnapshot().destination).toMatchObject({ setupStep: "signin" });
});

it("says that the guide did not open", async () => {
  const h = await mount();
  vi.spyOn(h.c, "configure").mockResolvedValue({
    id: "setup:guide",
    state: "refused",
    code: null,
  });
  await h.click("Read the setup guide");
  expect(h.host.querySelector('.setup-welcome [role="alert"]')).toBeTruthy();
});
