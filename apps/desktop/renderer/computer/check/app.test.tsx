import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { Actions } from "../../command/dispatch/actions";
import { AppSection } from "./app";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("offers to save a valid name and says what an invalid one lacks", () => {
  const onSave = vi.fn();
  const host = document.createElement("div");
  const root = createRoot(host);
  const show = (nameValid: boolean) =>
    act(() =>
      root.render(
        <AppSection
          app={{
            heading: "Heading",
            description: "Description",
            nameChanged: true,
            nameValid,
            offerSave: true,
          }}
          actions={{ allowed: () => true } as unknown as Actions}
          tunnelId={null}
          appName="Farol"
          checking={false}
          details={null}
          onName={vi.fn()}
          onSave={onSave}
        />,
      ),
    );
  const save = () =>
    [...host.querySelectorAll("button")].find(
      (b) => b.textContent === "Save app name",
    )!;
  show(true);
  expect(host.textContent).toContain("Tunnel · Connect this Mac first");
  act(() => save().click());
  expect(onSave).toHaveBeenCalledTimes(1);
  show(false);
  expect(save().disabled).toBe(true);
  expect(host.querySelector("#chatgpt-app-name-error")).not.toBeNull();
  act(() => root.unmount());
});
