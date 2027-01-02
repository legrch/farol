import { act } from "react";
import { expect, it } from "vitest";
import { mount } from "../../../../../tests/renderer/setup-fixture";

it("describes each step by its state and its status, and opens it", async () => {
  const h = await mount();
  const row = h.host.querySelector<HTMLButtonElement>(".setup-overview-step")!;
  for (const id of row.getAttribute("aria-describedby")!.split(" "))
    expect(h.host.querySelector(`#${id}`)?.textContent).toBeTruthy();
  await act(async () => row.click());
  expect(h.c.getSnapshot().destination).toMatchObject({ setupStep: "signin" });
});
