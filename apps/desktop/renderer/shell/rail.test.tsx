import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { bootstrap, fixture } from "../../../../tests/renderer/fixture";
import { WindowController } from "../../../../src/ui/renderer/controller";
import { useSetupIntents } from "../feedback";
import { Rail } from "./rail";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("lists the sections, or the settings pages with a way back", async () => {
  const f = fixture();
  vi.mocked(f.api.bootstrap).mockResolvedValue(bootstrap());
  const c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div");
  const root = createRoot(host);
  function Frame() {
    const snapshot = c.getSnapshot();
    const retained = useSetupIntents(c, snapshot);
    return (
      <Rail
        snapshot={snapshot}
        facade={c}
        retained={retained}
        inputsChanged={false}
      />
    );
  }
  c.navigate({ area: "home" });
  await act(async () => root.render(<Frame />));
  expect(host.querySelector("nav")!.getAttribute("aria-label")).toBe(
    "Sections",
  );
  expect(host.querySelector('[aria-label="Settings"]')).not.toBeNull();
  c.navigate({ area: "settings", page: "general" });
  await act(async () => root.render(<Frame />));
  expect(host.querySelector('[aria-label="Back to Farol"]')).not.toBeNull();
  expect(host.querySelector('[aria-label="Settings"]')).toBeNull();
  await act(async () => root.unmount());
  c.dispose();
});
