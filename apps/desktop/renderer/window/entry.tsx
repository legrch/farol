import { isCompactShell } from "../../ipc/shell/geometry";
import { StrictMode, useLayoutEffect, useRef } from "react";
import { ConnectionGuide } from "./ConnectionGuide";
import { createRoot } from "react-dom/client";
import { Services } from "../shell/Services";
import { WindowController } from "./controller";
import { Shell } from "../shell/Shell";
import type { PreloadApi } from "../contract/preload";
import {
  keepAppearance,
  keepShortcuts,
  restoreAppearance,
  restoreShortcuts,
} from "./stored";
// Only the fixed local shell document may enter the read-only guide mode.
function isGuideDocument(url: URL): boolean {
  return (
    url.protocol === "file:" &&
    url.hostname === "" &&
    url.pathname.endsWith("/shell.html") &&
    url.search === "" &&
    url.hash === "#farol-connection-guide"
  );
}

function GuideDocument() {
  const host = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    const guide = host.current?.querySelector("details");
    if (guide) guide.open = true;
  }, []);
  return (
    <main
      ref={host}
      className="settings-page"
      aria-label="Farol connection guide"
    >
      <ConnectionGuide />
    </main>
  );
}

function startGuide(): void {
  const host = document.getElementById("root");
  if (!host) throw new Error("RENDERER_ROOT_MISSING");
  document.title = "Farol connection guide";
  const root = createRoot(host);
  root.render(<GuideDocument />);
  window.addEventListener("pagehide", () => root.unmount(), { once: true });
}

function startApplication(): void {
  const api = (window as unknown as { farol: PreloadApi }).farol;
  const storage = () => localStorage;
  const controller = new WindowController(
    api,
    (value) => keepAppearance(storage, value),
    (value) => keepShortcuts(storage, value),
    () => isCompactShell(window.innerWidth),
  );
  restoreAppearance(storage, (value) => controller.appearance(value));
  const host = document.getElementById("root");
  if (!host) throw new Error("RENDERER_ROOT_MISSING");
  const root = createRoot(host);
  root.render(
    <StrictMode>
      <Services value={controller}>
        <Shell />
      </Services>
    </StrictMode>,
  );
  void controller
    .start()
    .then(() =>
      restoreShortcuts(storage, (value) => controller.shortcuts(value)),
    );
  window.addEventListener(
    "pagehide",
    () => {
      root.unmount();
      controller.dispose();
    },
    { once: true },
  );
}

const documentUrl = new URL(window.location.href);
if (documentUrl.hash !== "") {
  if (!isGuideDocument(documentUrl)) {
    throw new Error("GUIDE_DOCUMENT_MODE_INVALID");
  }
  startGuide();
} else {
  startApplication();
}
