import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";
import { PageNoticeBar } from "./PageNoticeBar";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

describe("the notice about the page", () => {
  it.each([
    [
      { kind: "link-refused", origin: "https://example.com:8443" },
      "https://example.com:8443",
      "open",
    ],
    [{ kind: "link-refused" }, "not opened inside Farol", undefined],
    [{ kind: "address-refused" }, "Farol does not open", undefined],
    [{ kind: "sign-in-failed" }, "sign-in page did not open", "again"],
    [
      { kind: "conversation-set-aside" },
      "could not read the saved conversation, so it kept that file aside",
      undefined,
    ],
    [
      { kind: "conversation-unread" },
      "could not restore the saved conversation, so it starts without it and tries again",
      undefined,
    ],
  ] as const)("says %j and offers its one step", (notice, text, action) => {
    vi.useFakeTimers();
    const onAnswer = vi.fn();
    const host = document.createElement("div");
    const root = createRoot(host);
    act(() =>
      root.render(
        createElement(PageNoticeBar, {
          notice: { id: 7, ...notice },
          onAnswer,
        }),
      ),
    );
    expect(host.textContent).toContain(text);
    const buttons = [...host.querySelectorAll("button")];
    expect(buttons.map((button) => button.textContent)).toEqual([
      ...(action ? [action === "open" ? "Open in browser" : "Try again"] : []),
      "Dismiss",
    ]);
    if (action) {
      act(() => buttons[0]!.click());
      expect(onAnswer).not.toHaveBeenCalled();
      act(() => void vi.advanceTimersByTime(1_000));
      act(() => buttons[0]!.click());
      expect(onAnswer).toHaveBeenCalledExactlyOnceWith(action, 7);
    }
    act(() => root.unmount());
    vi.useRealTimers();
  });

  it("always shows the end of a long site", () => {
    const origin = `https://accounts.google.com.${"a".repeat(80)}.evil.example`;
    const host = document.createElement("div");
    const root = createRoot(host);
    act(() =>
      root.render(
        createElement(PageNoticeBar, {
          notice: { id: 1, kind: "link-refused", origin },
          onAnswer: () => {},
        }),
      ),
    );
    const site = host.querySelector("[title]")!;
    expect(site.getAttribute("title")).toBe(origin);
    expect(site.textContent).toBe(`…${origin.slice(-60)}`);
    act(() => root.unmount());
  });
});
