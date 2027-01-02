import { afterEach, expect, it } from "vitest";
import { act, StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { KEEP_SETTINGS } from "../../computer/settings/held";
import { HeldCard } from "./HeldCard";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
afterEach(() => document.body.replaceChildren());

it.each([
  ["with a way to keep them", { disabled: false }, 1],
  ["while that cannot be sent", { disabled: true }, 0],
  ["with nothing to press", null, 0],
])("says what holds a change %s", async (_, keep, sent) => {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  let pressed = 0;
  await act(async () =>
    root.render(
      <StrictMode>
        <HeldCard
          held={{
            title: "Check your last change",
            said: "Held.",
            result: "Refused.",
            keep,
          }}
          onKeep={() => pressed++}
        />
      </StrictMode>,
    ),
  );
  expect(host.querySelector("section")?.getAttribute("aria-label")).toBe(
    "Access change not recorded",
  );
  expect([...host.querySelectorAll("p")].map((p) => p.textContent)).toEqual([
    "Held.",
    "Refused.",
  ]);
  const button = host.querySelector("button");
  expect(button?.textContent).toBe(keep ? KEEP_SETTINGS : undefined);
  await act(async () => button?.click());
  expect(pressed).toBe(sent);
  await act(async () => root.unmount());
});
