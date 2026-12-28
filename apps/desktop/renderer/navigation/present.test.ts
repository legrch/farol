import { describe, expect, it } from "vitest";
import type { Destination } from "../contract/destination";
import type { Intent } from "../contract/intent";
import type { WindowSnapshot } from "../contract/snapshot";
import { initial } from "../window/snapshot";
import {
  browserPresentationDue,
  ownOpenUnsettled,
  presentBrowserEarly,
  presentBrowserReply,
} from "./present";

const intent = (state: Intent["state"], code: string | null): Intent => ({
  id: "k",
  state,
  code,
});

const ready = (patch: Partial<WindowSnapshot> = {}): WindowSnapshot => ({
  ...initial,
  status: "current",
  runtime: "ready",
  ...patch,
});

const snap = (patch: Partial<WindowSnapshot> = {}): WindowSnapshot => ({
  ...initial,
  ...patch,
});
const dest = (patch: Partial<Destination>): Destination => ({
  ...initial.destination,
  ...patch,
});

describe("browser presentation", () => {
  it("refuses outside the browser area", () => {
    expect(presentBrowserEarly(ready(), "k")?.state).toBe("refused");
  });
  it("is already applied once the document is loaded or a task owns it", () => {
    const chat = { ...initial.destination, area: "chatgpt" as const };
    expect(
      presentBrowserEarly(ready({ destination: chat, route: "loaded" }), "k")
        ?.state,
    ).toBe("applied");
    expect(
      presentBrowserEarly(ready({ destination: { ...chat, taskId: "t" } }), "k")
        ?.state,
    ).toBe("applied");
  });
  it("keeps an unsettled own open and otherwise proceeds to transport", () => {
    const chat = { ...initial.destination, area: "chatgpt" as const };
    const open = ready({
      destination: chat,
      intents: { "settings:chatgpt.open-browser:": intent("unknown", null) },
    });
    expect(ownOpenUnsettled(open)).toBe(true);
    expect(presentBrowserEarly(open, "k")?.code).toBe(
      "CHATGPT_PRESENTATION_UNAVAILABLE",
    );
    const applied = ready({
      destination: chat,
      intents: { "settings:chatgpt.open-sign-in:": intent("applied", null) },
    });
    expect(ownOpenUnsettled(applied)).toBe(false);
    expect(presentBrowserEarly(applied, "k")).toBeNull();
  });
  it("a browser presentation reply is unknown when malformed", () => {
    const bad = { success: false } as Parameters<typeof presentBrowserReply>[1];
    expect(presentBrowserReply("k", bad).code).toBe(
      "CONFIGURATION_OUTCOME_UNKNOWN",
    );
    const refused = {
      success: true,
      data: { ok: false, error: "WHY" },
    } as unknown as Parameters<typeof presentBrowserReply>[1];
    expect(presentBrowserReply("k", refused)).toEqual(intent("refused", "WHY"));
  });
});

describe("browserPresentationDue", () => {
  it("is never due for a disposed or booting window", () => {
    expect(browserPresentationDue(snap(), true, false)).toBe(false);
    expect(browserPresentationDue(snap(), false, true)).toBe(false);
  });
  it("is not due outside the browser area", () => {
    expect(
      browserPresentationDue(
        snap({ destination: dest({ area: "home" }) }),
        false,
        false,
      ),
    ).toBe(false);
  });
});
