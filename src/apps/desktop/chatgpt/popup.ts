import type { BrowserWindow, WebContents } from "electron";
import { resolveChatGptWindowPresentation } from "../../../../apps/desktop/chat/policy";
import { adoptPopupWindow } from "../../../../apps/desktop/chat/ready";
import { gatePopupPage } from "./gate";
import type { LiveRoute } from "./live";
import { protectsManualMessages } from "./options";

export type Popups = Readonly<{
  // Takes a popup the page opened into the route's books.
  adopt: (popup: BrowserWindow) => void;
  // Shows or hides every popup as the presentation now says.
  reconcile: () => void;
  // Destroys every popup that still lives; the books keep it until `forget`.
  destroy: () => void;
  forget: () => void;
  // Popups whose gate is installed in the document they show. Only tests read
  // it from outside: the route has no use for it.
  gated: ReadonlySet<BrowserWindow>;
}>;

/** The popups of one route. The route shares `windows`, the ones it holds. */
export function createPopups(
  live: LiveRoute,
  windows: Set<BrowserWindow>,
  harden: (contents: WebContents) => void,
): Popups {
  const { options } = live;
  const ready = new Set<BrowserWindow>();
  const gated = new Set<BrowserWindow>();
  const generations = new WeakMap<BrowserWindow, number>();

  const reconcile = (popup: BrowserWindow): void => {
    popup.hide();
    const presentation = options.windowPresentation;
    if (!ready.has(popup)) return;
    if (protectsManualMessages(options) && !gated.has(popup)) return;
    if (presentation === undefined) {
      popup.show();
      return;
    }
    if (presentation.mode !== "secondary-visible") return;
    try {
      const resolved = resolveChatGptWindowPresentation(presentation, {
        width: 720,
        height: 760,
      });
      if (resolved.reveal !== "show-inactive") return;
      popup.setBounds(resolved.bounds);
      popup.showInactive();
    } catch {
      // No primary-display fallback and no reduced viewport. The popup stays
      // hidden until another display event makes exact placement possible.
    }
  };

  const book = {
    has: (popup: BrowserWindow) => windows.has(popup),
    generation: (popup: BrowserWindow) => generations.get(popup),
  };

  return {
    gated,
    adopt: (popup) =>
      adoptPopupWindow(popup, {
        books: {
          add: (candidate) => {
            windows.add(candidate);
          },
          resetGeneration: (candidate) => {
            generations.set(candidate, 0);
          },
          release: (candidate) => {
            windows.delete(candidate);
            ready.delete(candidate);
            gated.delete(candidate);
          },
          markReady: (candidate) => {
            ready.add(candidate);
          },
          advanceGeneration: (candidate) => {
            generations.set(candidate, (generations.get(candidate) ?? 0) + 1);
          },
          ungate: (candidate) => {
            gated.delete(candidate);
          },
          gate: (candidate) => {
            gated.add(candidate);
          },
        },
        harden: (candidate) => harden(candidate.webContents),
        hiddenFirst: () =>
          options.windowPresentation !== undefined ||
          options.requiredAppName !== undefined,
        requireApp: () => protectsManualMessages(options),
        reconcile,
        installGate: (candidate) => gatePopupPage(live, book, candidate),
        ...(options.onSignInPageFailed
          ? { failed: options.onSignInPageFailed }
          : {}),
      }),
    reconcile: () => {
      for (const popup of windows) if (!popup.isDestroyed()) reconcile(popup);
    },
    destroy: () => {
      for (const popup of windows) if (!popup.isDestroyed()) popup.destroy();
    },
    forget: () => {
      windows.clear();
      ready.clear();
      gated.clear();
    },
  };
}
