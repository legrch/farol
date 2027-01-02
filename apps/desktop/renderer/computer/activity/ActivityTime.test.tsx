import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { ActivityTime } from "./ActivityTime";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("shows the same instant in compact and full times and handles invalid dates", () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const at = Date.UTC(2026, 0, 2, 3, 4, 5);
  for (const compact of [false, true]) {
    act(() => root.render(<ActivityTime at={at} compact={compact} />));
    expect(host.querySelector("time")?.dateTime).toBe(
      new Date(at).toISOString(),
    );
  }
  act(() => root.render(<ActivityTime at={NaN} />));
  expect(host.textContent).toBe("Time unavailable");
  act(() => root.unmount());
});
