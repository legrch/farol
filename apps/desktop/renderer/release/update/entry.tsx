// The document of the updates window.
import { createRoot } from "react-dom/client";
import type { UpdatesAPI } from "../../../ipc/release/updates";
import { UpdatesWindow } from "./panel";

export function startUpdatesWindow(): void {
  const host = document.getElementById("root");
  if (!host) throw new Error("RENDERER_ROOT_MISSING");
  document.title = "Farol Updates";
  document.body.classList.add("native-updates-document");
  const api = (window as unknown as { farolUpdates: UpdatesAPI }).farolUpdates;
  const root = createRoot(host);
  root.render(<UpdatesWindow api={api} />);
  window.addEventListener("pagehide", () => root.unmount(), { once: true });
}
