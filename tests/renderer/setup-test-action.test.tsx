import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import { mount, readySettings } from "./setup-fixture";
import { deferred } from "./fixture";

// Real renderer/controller; scripted IPC only, no provider Send or Go authority.
const sentText = "Sent. This step completes when ChatGPT calls Farol.";
function named() {
  const value = readySettings();
  value.connectors.secureMcp.chatgptApp = {
    name: "Farol",
    tunnelId: "synthetic-tunnel",
    connectorGeneration: 1,
  };
  return value;
}
async function attach(value = named()) {
  const h = await mount({
    step: "attachment",
    value,
    signIn: "authenticated",
  });
  await h.confirmSignIn();
  const pings = () =>
    vi
      .mocked(h.f.api.configure)
      .mock.calls.filter(([c]) => c.kind === "connector.test-connection");
  return { ...h, pings };
}

describe("step four primary action", () => {
  it("lets completed Setup exit without requiring another ChatGPT test", async () => {
    const value = readySettings();
    value.setup.journey.dismissed = true;
    const h = await mount({
      step: "attachment",
      value,
      signIn: "authenticated",
    });
    await h.confirmSignIn();
    await act(async () => {
      h.c.navigate({ area: "home" });
      h.c.navigate({ area: "setup", setupStep: "attachment" });
    });
    const footer = h.host.querySelector(".setup-wizard-footer")!;
    expect(footer.contains(h.button("Test in ChatGPT")!)).toBe(true);
    expect(h.button("Back to Home")).toBeUndefined();
    expect(h.host.textContent).toContain("App added");
    expect(h.host.textContent).not.toContain("App added and tested");
  });
  it.each(["missing", "unconfirmed"])(
    "keeps exactly one footer Test visible for %s prerequisites",
    async (state) => {
      const h = await mount({
        step: "attachment",
        ...(state === "missing" ? {} : { value: named() }),
      });
      const footer = h.host.querySelector(".setup-wizard-footer")!;
      expect(footer.querySelectorAll(".primary")).toHaveLength(1);
      expect(footer.contains(h.button("Test in ChatGPT")!)).toBe(true);
      expect(h.button("Test in ChatGPT")?.disabled).toBe(state === "missing");
      expect(h.button("Start using Farol")).toBeUndefined();
    },
  );

  it("sends one Ping on a double click and says what completes the step", async () => {
    const h = await attach();
    const waiting = deferred<unknown>();
    h.reply(() => waiting.promise);
    const test = h.button("Test in ChatGPT")!;
    await act(async () => {
      test.click();
      test.click();
    });
    expect(h.pings()).toHaveLength(1);
    await act(async () =>
      waiting.resolve({ ok: true, snapshot: h.configuration() }),
    );
    await h.navigate("attachment");
    expect(h.host.textContent).toContain(sentText);
    expect(h.configuration().settings.setup.journey.dismissed).toBe(false);
  });

  it("completes the step when the confirmation arrives by itself", async () => {
    const h = await attach();
    h.reply(async () => ({ ok: true, snapshot: h.configuration() }));
    await h.click("Test in ChatGPT");
    await h.navigate("attachment");
    const confirmed = readySettings(true);
    confirmed.revision = h.configuration().settings.revision + 1;
    await h.publish(confirmed);
    expect(h.host.textContent).not.toContain(sentText);
    expect(h.host.textContent).toContain("ChatGPT used Farol");
    await vi.waitFor(() =>
      expect(h.f.api.configure).toHaveBeenCalledWith(
        expect.objectContaining({ kind: "setup.progress", dismissed: true }),
      ),
    );
    expect(h.pings()).toHaveLength(1);
  });
});
