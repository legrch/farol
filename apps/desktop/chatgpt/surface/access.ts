import type { RouteDocument } from "../navigation/document";
import { gateRoutePage } from "../navigation/gate";
import type { LiveRoute } from "./live";
import { protectsManualMessages } from "../options";
import type { ChatGptOpenResult } from "./surface";

type AccessPorts = Readonly<{
  opening: () => Promise<ChatGptOpenResult> | null;
  setOpening: (opening: Promise<ChatGptOpenResult> | null) => void;
  updateAdmitted: () => boolean;
  taskInFlight: () => boolean;
  openRouteWindow: (reveal?: boolean) => Promise<ChatGptOpenResult>;
  document: Pick<RouteDocument, "blockUnsafe" | "publish">;
}>;

/** Visible opens and hidden preloads share one in-progress window load. */
export class SurfaceAccess {
  // The page can finish loading after the opening promise has settled.
  private visible = true;

  wantsReveal = (): boolean => this.visible;

  constructor(
    private readonly live: LiveRoute,
    private readonly ports: AccessPorts,
  ) {}

  async open(): Promise<ChatGptOpenResult> {
    if (this.ports.updateAdmitted()) return { status: "unreachable" };
    this.visible = true;
    if (this.ports.opening()) {
      // Owner navigation exposes the retained browser immediately while its
      // original preload completes. Protected submission surfaces still wait.
      if (!protectsManualMessages(this.live.options)) {
        this.live.surface()?.reveal();
        this.live.surface()?.focus();
      }
      const opened = await this.ports.opening()!;
      return opened.status === "opened" ? this.open() : opened;
    }
    const retained = this.live.surface();
    if (retained && !retained.isDestroyed()) {
      if (protectsManualMessages(this.live.options)) {
        if (!this.live.loaded()) return { status: "unreachable" };
        const gate = await gateRoutePage(this.live, retained.webContents);
        if (gate !== "installed") {
          if (gate === "failed" && this.live.loaded()) {
            this.ports.document.blockUnsafe(retained.webContents);
          }
          return { status: "unreachable" };
        }
      }
      if (
        this.live.surface() !== retained ||
        retained.isDestroyed() ||
        (protectsManualMessages(this.live.options) && !this.live.loaded())
      ) {
        return { status: "unreachable" };
      }
      try {
        retained.reveal();
        retained.focus();
        return { status: this.live.loaded() ? "opened" : "unreachable" };
      } catch {
        return { status: "unreachable" };
      }
    }

    const opening = this.ports.openRouteWindow();
    this.ports.setOpening(opening);
    try {
      return await opening;
    } finally {
      this.releaseOpening(opening);
    }
  }

  private releaseOpening(opening: Promise<ChatGptOpenResult>): void {
    if (this.ports.opening() !== opening) return;
    this.ports.setOpening(null);
    // A loaded event before this point cannot admit a sign-in read. Publish
    // again only after the original opener releases its admission latch.
    if (!this.live.loaded()) return;
    const surface = this.live.surface();
    if (!surface || surface.isDestroyed()) return;
    try {
      this.ports.document.publish("loaded");
    } catch {
      // Observers cannot turn a completed browser open into an unknown result.
    }
  }

  /** Load the existing browser profile without revealing, focusing or sending. */
  async preload(): Promise<ChatGptOpenResult> {
    if (this.ports.updateAdmitted() || this.ports.taskInFlight())
      return { status: "unreachable" };
    const pending = this.ports.opening();
    if (pending) return pending;
    const retained = this.live.surface();
    if (retained && !retained.isDestroyed())
      return { status: this.live.loaded() ? "opened" : "unreachable" };
    this.visible = false;
    const opening = this.ports.openRouteWindow(false);
    this.ports.setOpening(opening);
    try {
      return await opening;
    } finally {
      this.releaseOpening(opening);
    }
  }
}
