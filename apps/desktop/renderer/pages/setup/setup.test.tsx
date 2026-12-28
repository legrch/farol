import { act } from "react";
import { describe, expect, it } from "vitest";
import { settings } from "../../../../../tests/renderer/fixture";
import {
  mount,
  readySettings,
} from "../../../../../tests/renderer/setup-fixture";

const button = (host: Element, label: string) =>
  [...host.querySelectorAll<HTMLButtonElement>("button")].find(
    (node) => node.textContent?.trim() === label,
  );
const progress = (c: { getSnapshot(): { destination: unknown } }) =>
  c.getSnapshot().destination;

describe("setup wizard footer", () => {
  it("holds Continue until the step's own check passes", async () => {
    const f = await mount({ step: "signin", value: settings() });
    expect(button(f.host, "Continue")!.disabled).toBe(true);
    await act(async () => button(f.host, "Previous step")!.click());
    expect(progress(f.c)).toMatchObject({ setupStep: "overview" });
    expect(f.host.textContent).toContain("0 of 4 steps ready");
    await act(async () => button(f.host, "Start setup")!.click());
    expect(progress(f.c)).toMatchObject({ setupStep: "signin" });
  });

  const finish = async () => {
    const h = await mount({
      step: "attachment",
      value: readySettings(true),
      signIn: "authenticated",
    });
    await h.confirmSignIn();
    expect(h.button("Start using Farol")?.disabled).toBe(false);
    return h;
  };

  it("stays in setup when the dismissal is not confirmed", async () => {
    const h = await finish();
    h.reply(() => {
      throw new Error("lost");
    });
    await h.click("Start using Farol");
    expect(progress(h.c)).toMatchObject({ area: "setup" });
  });

  it("leaves setup once the saved dismissal reads back", async () => {
    const h = await finish();
    await h.click("Start using Farol");
    expect(progress(h.c)).toMatchObject({ area: "home" });
    expect(h.configuration().settings.setup.journey.dismissed).toBe(true);
  });
});
