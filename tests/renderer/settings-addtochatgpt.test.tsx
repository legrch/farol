import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import type { ProductConfigurationCommand } from "../../apps/desktop/ipc/configuration/contract";
import { deferred } from "./fixture";
import { change, mount, readySettings } from "./setup-fixture";

// Pins the Setup "Add to ChatGPT" page (the AddToChatGPT component) through the
// real renderer and controller with scripted configuration replies. No live
// ChatGPT, tunnel or native evidence: only the commands the page sends and the
// states it presents for them.
const lostResult = "scripted lost acknowledgement";

function named() {
  const value = readySettings();
  value.connectors.secureMcp.chatgptApp = {
    name: "Farol",
    tunnelId: "synthetic-tunnel",
    connectorGeneration: 1,
  };
  return value;
}
async function attach(
  options: { value?: ReturnType<typeof readySettings> } = {},
) {
  const h = await mount({
    step: "attachment",
    value: options.value ?? readySettings(),
    signIn: "authenticated",
  });
  await h.confirmSignIn();
  vi.mocked(h.f.api.configure).mockClear();
  const sent = () =>
    vi
      .mocked(h.f.api.configure)
      .mock.calls.map(([command]) => command as ProductConfigurationCommand)
      // Showing the ChatGPT page is not the page's own command.
      .filter(
        (command) =>
          command.kind !== "chatgpt.observe-sign-in" &&
          command.kind !== "chatgpt.present-browser",
      );
  const nameField = () =>
    h.host.querySelector<HTMLInputElement>('[aria-label="ChatGPT app name"]')!;
  const gate = () => h.host.querySelector<HTMLElement>(".setup-gate-status")!;
  return { ...h, sent, nameField, gate };
}
const texts = (parent: Element, selector: string) =>
  [...parent.querySelectorAll(selector)].map((e) => e.textContent);
const reflect = (h: { configuration(): unknown }) => async () => ({
  ok: true as const,
  snapshot: h.configuration(),
});

describe("Setup Add to ChatGPT page", () => {
  it("lays out the app section for a first-run profile", async () => {
    const h = await attach();
    const section = h.host.querySelector(
      'section[aria-label="Create the ChatGPT app"]',
    )!;
    expect(section.querySelector("h3")?.textContent).toBe(
      "1. Add your app in ChatGPT",
    );
    expect(texts(section, ":scope > p")).toEqual([
      "Create a new app, or use the one already connected to this tunnel.",
      "Use this Mac’s tunnel ID in ChatGPT. A matching app name does not guarantee that the app connects to this Mac.",
    ]);
    expect(section.querySelector(":scope > p.description")).toBeTruthy();
    expect(section.querySelector("p.setup-connection-hint")?.className).toBe(
      "description setup-connection-hint",
    );
    const details = section.querySelector<HTMLElement>("dl.setup-app-values")!;
    expect(details.getAttribute("aria-label")).toBe(
      "Connection details for this Mac",
    );
    expect(texts(details, "dt")).toEqual([
      "Name",
      "Connection",
      "App authentication",
    ]);
    const input = h.nameField();
    expect(input.className).toBe("field");
    expect(input.value).toBe("Farol");
    expect(input.maxLength).toBe(64);
    expect(input.disabled).toBe(false);
    expect(input.getAttribute("aria-describedby")).toBe(
      "chatgpt-app-name-hint",
    );
    const hint = h.host.querySelector("#chatgpt-app-name-hint")!;
    expect(hint.className).toBe("description");
    expect(hint.textContent).toBe(
      "Use the exact name shown in ChatGPT. For a separate test app, use Farol Dev.",
    );
    expect(texts(details, "dd").slice(1)).toEqual([
      "Tunnel · synthetic-tunnel",
      "No additional sign-in" +
        "Choose None in the app’s authentication settings. Your ChatGPT account stays signed in separately.",
    ]);
    // Nothing is chosen yet: the prefilled name still has to be saved.
    expect(h.button("Save app name")).toBeTruthy();
    expect(h.host.querySelector('[role="status"]')?.textContent).not.toContain(
      "Enter 1–64",
    );
  });

  it("lays out the check section and the footer Test action", async () => {
    const h = await attach();
    const section = h.host.querySelector(
      'section[aria-label="Test in ChatGPT"]',
    )!;
    expect(section.className).toBe("setup-test");
    expect(section.querySelector("h3")?.textContent).toBe(
      "2. Check the connection",
    );
    const blocked = section.querySelector("#setup-test-blocked")!;
    expect(blocked.className).toBe("description");
    expect(blocked.textContent).toBe(
      "Send one test message. Farol marks the app as connected when ChatGPT answers through it.",
    );
    const status = h.gate();
    expect(status.className).toBe("setup-result setup-gate-status");
    expect(status.getAttribute("role")).toBe("status");
    expect(status.getAttribute("data-result-state")).toBe("missing");
    expect(status.querySelector("strong")?.textContent).toBe(
      "Ready when your app is added",
    );
    expect(status.querySelector("p")?.textContent).toBe(
      "Add the app above, then send the test.",
    );
    expect(texts(status, "button")).toEqual([]);
    const footer = h.host.querySelector(".setup-wizard-footer")!;
    const test = h.button("Test in ChatGPT")!;
    expect(
      footer.querySelector(".setup-test-action-slot")?.contains(test),
    ).toBe(true);
    expect(section.contains(test)).toBe(false);
    expect(test.className).toBe("primary");
    expect(test.type).toBe("button");
    expect(test.disabled).toBe(false);
    expect(test.hasAttribute("aria-describedby")).toBe(false);
    expect(test.title).toBe("Send one test message to your app in a new chat");
  });

  it("opens the ChatGPT Apps help page from the walkthrough link", async () => {
    const h = await attach();
    const open = h.button("Open ChatGPT Apps")!;
    expect(open.className).toBe("text-button");
    await act(async () => open.click());
    await vi.waitFor(() => expect(h.sent()).toHaveLength(1));
    expect(h.sent()[0]).toEqual({
      kind: "onboarding.open-help",
      destination: "chatgpt",
    });
  });

  it("explains a Mac without a tunnel and blocks the test", async () => {
    const h = await mount({ step: "attachment" });
    expect(h.host.querySelector(".setup-app-values")?.textContent).toContain(
      "ConnectionTunnel · Connect this Mac first",
    );
    const note = h.host.querySelector('.setup-app-values p[role="status"]')!;
    expect(note.textContent).toBe(
      "Enter 1–64 letters, numbers, spaces, periods, underscores or hyphens. Start with a letter or number.",
    );
    expect(h.button("Save app name")).toBeUndefined();
    expect(h.host.querySelector("#setup-test-earlier")?.textContent).toBe(
      "Finish Sign in first. The test cannot run before it.",
    );
    expect(h.button("Open Sign in")).toBeTruthy();
    expect(h.button("Test in ChatGPT")!.disabled).toBe(true);
    await act(async () => h.button("Test in ChatGPT")!.click());
    expect(
      vi
        .mocked(h.f.api.configure)
        .mock.calls.filter(([c]) => c.kind !== "chatgpt.observe-sign-in"),
    ).toEqual([]);
  });

  it("offers the saved name and defaults a Dev build to Farol Dev", async () => {
    const value = readySettings();
    value.connectors.secureMcp.chatgptApp = {
      name: "Farol Preview",
      tunnelId: "synthetic-tunnel",
      connectorGeneration: 1,
    };
    const h = await attach({ value });
    expect(h.nameField().value).toBe("Farol Preview");
    expect(h.button("Save app name")).toBeUndefined();
  });

  it.each([
    ["dev", "Farol Dev"],
    ["owner-preview", "Farol Preview"],
  ] as const)(
    "defaults the %s environment to %s",
    async (environment, name) => {
      const h = await attach();
      await h.renderSetup({ ...h.c.getSnapshot(), environment }, h.c);
      expect(h.nameField().value).toBe(name);
    },
  );

  it("shows Save app name for an edited name and sends the exact selection", async () => {
    const h = await attach();
    await change(h.nameField(), "Farol Dev");
    const save = h.button("Save app name")!;
    expect(save.className).toBe("subtle");
    expect(save.type).toBe("button");
    expect(save.disabled).toBe(false);
    expect(h.host.querySelector("#setup-test-blocked")?.textContent).toBe(
      "Send one test message. Farol marks the app as connected when ChatGPT answers through it.",
    );
    h.reply(reflect(h));
    await act(async () => save.click());
    await vi.waitFor(() => expect(h.sent()).toHaveLength(1));
    expect(h.sent()[0]).toEqual({
      kind: "connector.select-chatgpt-app",
      name: "Farol Dev",
      tunnelId: "synthetic-tunnel",
      connectorGeneration: 1,
    });
  });

  it.each(["", "-leading hyphen", "has/slash", "x".repeat(65)])(
    "refuses to save or test the invalid name %j",
    async (invalid) => {
      const h = await attach();
      await change(h.nameField(), invalid);
      // maxLength is not enforced for scripted input; the schema is.
      const note = [...h.host.querySelectorAll('p[role="status"]')].find((p) =>
        p.textContent?.startsWith("Enter 1–64"),
      )!;
      expect(note.className).toBe("description");
      expect(note.textContent).toBe(
        "Enter 1–64 letters, numbers, spaces, periods, underscores or hyphens. Start with a letter or number.",
      );
      expect(h.button("Save app name")?.disabled ?? true).toBe(true);
      expect(h.button("Test in ChatGPT")!.disabled).toBe(true);
      await act(async () => h.button("Test in ChatGPT")!.click());
      expect(h.sent()).toEqual([]);
    },
  );

  const ping = {
    kind: "connector.test-connection",
    operationId: expect.any(String),
  };

  it("saves the shown name and then sends one Ping", async () => {
    const h = await attach();
    let saved = readySettings();
    const sending = deferred<unknown>();
    h.reply((command) => {
      if (command.kind === "connector.select-chatgpt-app") {
        saved = structuredClone(saved);
        saved.revision = 2;
        saved.connectors.secureMcp.chatgptApp = {
          name: command.name,
          tunnelId: command.tunnelId,
          connectorGeneration: command.connectorGeneration,
        };
        return { ok: true, snapshot: { status: "ready", settings: saved } };
      }
      return sending.promise;
    });
    await change(h.nameField(), "Farol Dev");
    expect(h.button("Test in ChatGPT")!.disabled).toBe(false);
    await act(async () => h.button("Test in ChatGPT")!.click());
    await vi.waitFor(() => expect(h.sent()).toHaveLength(2));
    expect(h.sent()).toEqual([
      {
        kind: "connector.select-chatgpt-app",
        name: "Farol Dev",
        tunnelId: "synthetic-tunnel",
        connectorGeneration: 1,
      },
      ping,
    ]);
    expect(h.c.getSnapshot().destination).toMatchObject({
      area: "chatgpt",
      connectionCheckReturn: true,
    });
    await act(async () =>
      sending.resolve({ ok: true, snapshot: h.configuration() }),
    );
  });

  it("does not send the test when the app selection is refused", async () => {
    const h = await attach();
    h.reply(async () => ({
      ok: false,
      error: "SETTINGS_WRITE_FAILED",
      snapshot: h.configuration(),
    }));
    await act(async () => h.button("Test in ChatGPT")!.click());
    await vi.waitFor(() => expect(h.sent()).toHaveLength(1));
    expect(h.sent()[0]).toMatchObject({ kind: "connector.select-chatgpt-app" });
    expect(h.c.getSnapshot().destination.area).toBe("setup");
  });

  it("shows a confirmed app as connected", async () => {
    const h = await attach({ value: readySettings(true) });
    const status = h.gate();
    expect(status.getAttribute("data-result-state")).toBe("success");
    expect(status.querySelector("strong")?.textContent).toBe(
      "ChatGPT is connected",
    );
    expect(status.querySelector("p")?.textContent).toBe(
      "ChatGPT called Farol and reached this Mac.",
    );
    const success = h.host.querySelector(".setup-test .setup-success")!;
    expect(success.getAttribute("role")).toBe("status");
    expect(success.querySelector("strong")?.textContent).toBe(
      "✓ Everything works",
    );
    expect(success.querySelector("p")?.textContent).toBe(
      "ChatGPT used Farol and reached this Mac.",
    );
  });

  it("presents a completed Setup as a saved app with an optional test", async () => {
    const value = readySettings(true);
    value.setup.journey.dismissed = true;
    const h = await attach({ value });
    expect(texts(h.host, ".settings-page h3")).toEqual([
      "Your ChatGPT app",
      "Connection test",
    ]);
    expect(h.host.textContent).toContain(
      "Your app was added and tested during setup.",
    );
    const status = h.gate();
    expect(status.getAttribute("data-result-state")).toBe("success");
    expect(status.querySelector("strong")?.textContent).toBe(
      "App added and tested",
    );
    expect(h.host.querySelector("#setup-test-blocked")?.textContent).toBe(
      "A new connection test is optional. Current connection status is shown on Home.",
    );
    expect(h.button("Test in ChatGPT")!.hasAttribute("aria-describedby")).toBe(
      false,
    );
  });

  it.each([
    ["refused", "CHATGPT_COMPOSER_DRAFT_PRESENT", "already has a draft"],
    ["unknown", "CONNECTION_CHECK_OUTCOME_UNKNOWN", "Not known whether"],
  ])(
    "says what a %s Ping came to, and offers it again",
    async (_, error, words) => {
      const h = await attach({ value: named() });
      h.reply(async () => ({ ok: false, error, snapshot: h.configuration() }));
      await act(async () => h.button("Test in ChatGPT")!.click());
      await vi.waitFor(() => expect(h.sent()).toEqual([ping]));
      await h.navigate("attachment");
      expect(h.host.querySelector(".setup-test")!.textContent).toContain(words);
      expect(h.button("Test in ChatGPT")!.disabled).toBe(false);
      expect(h.sent()).toHaveLength(1);
    },
  );
});
