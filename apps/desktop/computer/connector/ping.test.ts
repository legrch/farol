import { describe, expect, it, vi } from "vitest";
import {
  openAdmission,
  openFacts,
} from "../../../../tests/support/desktop-admission";
import { published } from "../../../../tests/fixtures/steps";
import { guidedSettingsFixture } from "../../../../tests/fixtures/guided-onboarding";
import type { ProductConfigurationResult } from "../../ipc/configuration/contract";
import { createConnectorPing, PING_PROMPT } from "./ping";

function build() {
  const settings = guidedSettingsFixture();
  const connector = settings.connectors.secureMcp;
  connector.chatgptApp = {
    name: "Farol Dev",
    tunnelId: connector.tunnelId!,
    connectorGeneration: connector.generation,
  };
  const snapshot = published(settings);
  const state = {
    status: "ready" as "ready" | "error",
    selectedApp: snapshot.assessment?.selectedApp,
    embedded: true,
    route: true,
  };
  const calls: string[] = [];
  const route = {
    open: vi.fn(async () => ({ status: "opened" as string })),
    composerHoldsContent: vi.fn(async (_appName: string) => {
      calls.push("draft");
      return false;
    }),
    openOrdinaryChat: vi.fn(async () => {
      calls.push("new-chat");
      return { status: "opened" as string };
    }),
    runReadonlyTask: vi.fn(async (..._args: unknown[]) => {
      calls.push("send");
      return { state: "send_requested", code: null } as {
        state: string;
        code: string | null;
      };
    }),
  };
  const facts = openFacts();
  const admission = openAdmission({ engineDown: () => false }, facts);
  const made = createConnectorPing({
    configuration: () =>
      ({
        snapshot: () =>
          state.status === "ready"
            ? {
                ...snapshot,
                assessment: {
                  ...snapshot.assessment,
                  selectedApp: state.selectedApp,
                },
              }
            : { status: "error", error: "SETTINGS_READ_FAILED" },
      }) as never,
    chatGptRoute: () => (state.route ? (route as never) : null),
    desktopAdmission: admission,
    configurationFailure: (error) =>
      ({ ok: false, error }) as ProductConfigurationResult,
    embeddedBrowserEnabled: () => state.embedded,
  });
  let presses = 0;
  // Each call is a new press, unless it names one.
  const ping = (press = `press-${(presses += 1)}`) => made.ping(press);
  return { ping, route, admission, facts, state, settings, calls };
}
type Fixture = ReturnType<typeof build>;

const sendArguments = (f: Fixture) =>
  f.route.runReadonlyTask.mock.calls[0] as unknown as [
    string,
    unknown[],
    { ping: boolean; beforeSend(): boolean },
    { name: string },
  ];

describe("Ping", () => {
  it("sends one text in a new ordinary chat with the chosen app, and ends at the click", async () => {
    const f = build();
    const result = await f.ping();
    expect(result).toMatchObject({ ok: true });
    expect(result).not.toHaveProperty("evidence");
    expect(f.calls).toEqual(["draft", "new-chat", "send"]);
    expect(f.route.composerHoldsContent).toHaveBeenCalledWith("Farol Dev");
    const [prompt, files, observer, app] = sendArguments(f);
    expect(PING_PROMPT).toBe("farol test");
    expect([prompt, files, app]).toEqual([
      "farol test",
      [],
      { name: "Farol Dev" },
    ]);
    expect(observer.ping).toBe(true);
    expect(f.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("does not ask what state the connector is in", async () => {
    const f = build();
    const connector = f.settings.connectors.secureMcp;
    connector.runtime = null;
    connector.confirmed = null;
    f.settings.setup.connect.outcomeUnknown = true;
    expect(await f.ping()).toMatchObject({ ok: true });
  });

  it("holds the ChatGPT admission, and only it, while the message is on its way", async () => {
    const f = build();
    let during: boolean[] = [];
    f.route.runReadonlyTask.mockImplementationOnce(async () => {
      during = [
        f.admission.occupied("chatgpt-task"),
        f.admission.occupied("connector-task"),
      ];
      expect(await f.ping()).toMatchObject({
        error: "CHATGPT_TASK_IN_PROGRESS",
      });
      return { state: "send_requested", code: null };
    });
    expect(await f.ping()).toMatchObject({ ok: true });
    expect(during).toEqual([true, false]);
    expect(f.route.runReadonlyTask).toHaveBeenCalledTimes(1);
  });

  it("sends once for one press, however often its command arrives", async () => {
    const f = build();
    f.route.runReadonlyTask.mockRejectedValueOnce(new Error("lost"));
    const [first, during] = await Promise.all([f.ping("a"), f.ping("a")]);
    const late = await f.ping("a");
    for (const answer of [first, during, late])
      expect(answer).toMatchObject({
        error: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
      });
    expect(f.route.runReadonlyTask).toHaveBeenCalledTimes(1);
    expect(await f.ping("b")).toMatchObject({ ok: true });
    expect(f.route.runReadonlyTask).toHaveBeenCalledTimes(2);
  });

  it("touches nothing while Go holds tasks off", async () => {
    const f = build();
    vi.spyOn(f.facts, "enter").mockResolvedValueOnce({
      entered: false,
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(await f.ping()).toEqual({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(f.route.open).not.toHaveBeenCalled();
    expect(f.admission.occupied("chatgpt-task")).toBe(false);
  });

  it.each<[string, string, (f: Fixture) => void]>([
    [
      "no readable settings",
      "SETTINGS_UNAVAILABLE",
      (f) => (f.state.status = "error"),
    ],
    [
      "no embedded browser",
      "CHATGPT_ROUTE_UNAVAILABLE",
      (f) => (f.state.embedded = false),
    ],
    [
      "no ChatGPT route",
      "CHATGPT_ROUTE_UNAVAILABLE",
      (f) => (f.state.route = false),
    ],
    [
      "a page that does not open",
      "CHATGPT_ROUTE_UNAVAILABLE",
      (f) => f.route.open.mockResolvedValue({ status: "unreachable" }),
    ],
    [
      "no chosen app",
      "CONNECTOR_APP_TARGET_REQUIRED",
      (f) => (f.state.selectedApp = undefined),
    ],
    [
      "a draft in the composer",
      "CHATGPT_COMPOSER_DRAFT_PRESENT",
      (f) => f.route.composerHoldsContent.mockResolvedValue(true),
    ],
    [
      "a new chat that does not open",
      "CHATGPT_ROUTE_UNAVAILABLE",
      (f) =>
        f.route.openOrdinaryChat.mockResolvedValue({ status: "unreachable" }),
    ],
  ])("sends nothing with %s", async (_name, error, change) => {
    const f = build();
    change(f);
    expect(await f.ping()).toEqual({ ok: false, error });
    expect(f.route.runReadonlyTask).not.toHaveBeenCalled();
    expect(f.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("leaves a draft where it is", async () => {
    const f = build();
    f.route.composerHoldsContent.mockResolvedValue(true);
    await f.ping();
    expect(f.route.openOrdinaryChat).not.toHaveBeenCalled();
  });

  it.each([
    ["failed_before_submit", "CHATGPT_APP_SELECTION_MISSING"],
    ["failed_before_submit", "CHATGPT_APP_SELECTION_AMBIGUOUS"],
    ["failed_before_submit", "CHATGPT_SUBMIT_UNAVAILABLE"],
    ["not_authenticated", "CHATGPT_SIGN_IN_REQUIRED"],
  ])("answers a turn that ends %s with %s", async (state, code) => {
    const f = build();
    f.route.runReadonlyTask.mockResolvedValueOnce({ state, code });
    expect(await f.ping()).toEqual({ ok: false, error: code });
  });

  it("names a refusal the window has no word for as nothing sent", async () => {
    const f = build();
    f.route.runReadonlyTask.mockResolvedValueOnce({
      state: "failed_before_submit",
      code: "CHATGPT_APP_TARGET_INVALID",
    });
    expect(await f.ping()).toEqual({
      ok: false,
      error: "CHATGPT_SUBMIT_UNAVAILABLE",
    });
  });

  it.each([
    [
      "an unknown outcome",
      (f: Fixture) =>
        f.route.runReadonlyTask.mockResolvedValueOnce({
          state: "outcome_unknown",
          code: "CHATGPT_TASK_ERROR",
        }),
    ],
    [
      "a turn that throws",
      (f: Fixture) =>
        f.route.runReadonlyTask.mockRejectedValueOnce(new Error("lost")),
    ],
  ])("never sends again after %s", async (_name, lose) => {
    const f = build();
    lose(f);
    expect(await f.ping()).toEqual({
      ok: false,
      error: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
    });
    expect(f.route.runReadonlyTask).toHaveBeenCalledTimes(1);
    expect(f.admission.occupied("chatgpt-task")).toBe(false);
  });

  it("closes the gate before the click once Quit began or the route was replaced", async () => {
    const f = build();
    await f.ping();
    const { beforeSend } = sendArguments(f)[2];
    expect(beforeSend()).toBe(true);
    f.state.route = false;
    expect(beforeSend()).toBe(false);
    f.state.route = true;
    f.admission.beginQuit();
    expect(beforeSend()).toBe(false);
  });
});
