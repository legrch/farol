import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";
import { PageNoticeBar } from "./notice";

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
  ] as const)("says %j and offers its one step", (notice, text, action) => {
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
      expect(onAnswer).toHaveBeenCalledExactlyOnceWith(action, 7);
    }
    act(() => root.unmount());
  });
});
