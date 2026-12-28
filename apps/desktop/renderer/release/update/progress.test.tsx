import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { updateDownloadMessage } from "./model";
import { UpdateDownloadProgress } from "./progress";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

it("shows transferred bytes only while transferring", () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  act(() =>
    root.render(
      <UpdateDownloadProgress
        update={{
          phase: "downloading",
          progress: {
            stage: "transferring",
            receivedBytes: 1_999_999,
            totalBytes: 2_000_000,
          },
        }}
      />,
    ),
  );
  expect(host.textContent).toBe("99% · 2.0 of 2.0 MB");
  for (const update of [
    { phase: "downloading" },
    { phase: "downloading", progress: { stage: "verifying" } },
  ] as const) {
    act(() => root.render(<UpdateDownloadProgress update={update} />));
    expect(host.textContent).toBe("");
  }
  act(() => root.unmount());
});

it("says when the download is being checked", () => {
  expect(
    updateDownloadMessage({
      phase: "downloading",
      progress: { stage: "verifying" },
    }),
  ).toContain("Checking");
  expect(updateDownloadMessage({ phase: "downloading" })).toContain(
    "Downloading",
  );
});
