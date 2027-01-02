import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { SelectedFile, type Preview } from "./SelectedFile";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

it("says that credential defaults stay denied without custom exclusions", async () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const preview = { excludedPaths: [] } as unknown as Preview;
  await act(async () =>
    root.render(
      <SelectedFile preview={preview} revision={2}>
        <button type="button">Act</button>
      </SelectedFile>,
    ),
  );
  expect(host.textContent).toContain("Credential defaults remain denied.");
  expect(host.textContent).toContain("Configuration revision: 2");
  expect(host.querySelector("button")!.textContent).toBe("Act");
  await act(async () => root.unmount());
});
