import { expect, it, vi } from "vitest";
import { mount } from "../../../../../tests/renderer/setup-fixture";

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
