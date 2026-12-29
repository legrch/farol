import { installWait } from "./install";
import { refusedAnAddress } from "../surface/harden";

type PopupContents = Readonly<{
  on(
    event: "did-start-navigation" | "did-redirect-navigation",
    listener: (
      event: unknown,
      url: string,
      inPlace: boolean,
      isMainFrame: boolean,
    ) => void,
  ): unknown;
  on(
    event:
      | "did-navigate"
      | "did-finish-load"
      | "render-process-gone"
      | "did-stop-loading",
    listener: () => void,
  ): unknown;
  getURL(): string;
  on(
    event: "did-fail-load",
    listener: (
      event: unknown,
      code: number,
      description: string,
      url: string,
      isMainFrame: boolean,
    ) => void,
  ): unknown;
  on(
    event: "did-navigate-in-page",
    listener: (event: unknown, url: string, isMainFrame: boolean) => void,
  ): unknown;
}>;

// The part of an Electron `BrowserWindow` the adoption uses.
export type AdoptedPopup = Readonly<{
  webContents: PopupContents;
  isDestroyed: () => boolean;
  hide: () => void;
  destroy: () => void;
  on(event: "closed" | "close", listener: () => void): unknown;
  once(event: "ready-to-show", listener: () => void): unknown;
}>;

// The route's popup books, one write at a time.
type PopupBooks<Popup> = Readonly<{
  add: (popup: Popup) => void;
  resetGeneration: (popup: Popup) => void;
  // The popup closed: forgotten by the window, ready and gate books.
  release: (popup: Popup) => void;
  markReady: (popup: Popup) => void;
  advanceGeneration: (popup: Popup) => void;
  ungate: (popup: Popup) => void;
  gate: (popup: Popup) => void;
}>;

export type PopupAdoptionPorts<Popup> = Readonly<{
  books: PopupBooks<Popup>;
  // The popup's own hardening.
  harden: (popup: Popup) => void;
  // A window presentation or a required app asks for a hidden first show.
  hiddenFirst: () => boolean;
  requireApp: () => boolean;
  reconcile: (popup: Popup) => void;
  installGate: (popup: Popup) => Promise<"installed" | "failed" | "stale">;
  // The popup could not be used and was closed.
  failed?: () => void;
}>;

/**
 * Takes a popup the page opened into the route's books and hardens it. With a
 * window presentation or a required app it is hidden until it is ready to
 * show; on a protected surface every full navigation hides it again and drops
 * its gate, and it is destroyed when its submission gate cannot be installed.
 */
export function adoptPopupWindow<Popup extends AdoptedPopup>(
  popup: Popup,
  ports: PopupAdoptionPorts<Popup>,
): void {
  const { books } = ports;
  books.add(popup);
  books.resetGeneration(popup);
  ports.harden(popup);
  // A protected surface has its own rule for a popup that fails.
  if (ports.failed && !ports.requireApp()) closeUnusable(popup, ports.failed);
  popup.on("closed", () => {
    books.release(popup);
  });
  if (ports.hiddenFirst()) {
    popup.hide();
    popup.once("ready-to-show", () => {
      if (popup.isDestroyed()) return;
      books.markReady(popup);
      ports.reconcile(popup);
    });
  }
  if (ports.requireApp()) {
    // A finished load whose gate is not yet installed. An in-page change can
    // supersede that install; the latest install then gates the same document,
    // once. A full navigation, a load failure or a lost renderer ends the wait
    // without gating, so a superseded install never gates a document it did
    // not describe.
    const wait = installWait();
    // The main-frame navigation being followed, as on the route: a failure of
    // an earlier navigation never describes its successor's document.
    let currentNavigationUrl: string | null = null;
    popup.webContents.on(
      "did-redirect-navigation",
      (_event, url, _inPlace, isMainFrame) => {
        if (isMainFrame) currentNavigationUrl = url;
      },
    );
    const conclude = (id: number, gate: "installed" | "failed" | "stale") => {
      if (gate === "stale" || !wait.isLatest(id)) return;
      if (gate === "failed") {
        wait.end();
        if (!popup.isDestroyed()) popup.destroy();
        return;
      }
      if (!wait.claim(id) || popup.isDestroyed()) return;
      books.gate(popup);
      ports.reconcile(popup);
    };
    popup.webContents.on(
      "did-start-navigation",
      (_event, url, inPlace, isMainFrame) => {
        if (!isMainFrame || inPlace || popup.isDestroyed()) return;
        currentNavigationUrl = url;
        wait.end();
        books.advanceGeneration(popup);
        books.ungate(popup);
        popup.hide();
      },
    );
    popup.webContents.on("did-finish-load", () => {
      const id = wait.begin(true);
      void ports.installGate(popup).then((gate) => conclude(id, gate));
    });
    popup.webContents.on(
      "did-navigate-in-page",
      (_event, _url, isMainFrame) => {
        if (!isMainFrame) return;
        books.advanceGeneration(popup);
        const id = wait.begin(false);
        void ports.installGate(popup).then((gate) => conclude(id, gate));
      },
    );
    popup.webContents.on(
      "did-fail-load",
      (_event, code, _description, url, isMainFrame) => {
        // A cancellation describes no document, as on the route.
        if (!isMainFrame || code === -3) return;
        if (currentNavigationUrl !== null && url !== currentNavigationUrl)
          return;
        wait.end();
      },
    );
    popup.webContents.on("render-process-gone", () => {
      wait.end();
    });
  }
}

// How long a popup may take to show its first page.
const POPUP_ANSWER_MS = 30_000;

// Closes a popup that failed to load, lost its process, stayed blank or never
// answered, and says so. One the owner or the page is closing says nothing,
// and neither does one left blank by a refused address: that is already said.
function closeUnusable(popup: AdoptedPopup, failed: () => void): void {
  let closing = false;
  // The main-frame navigation now under way: an older one failing late is no
  // failure of this popup.
  let current: string | null = null;
  const contents = popup.webContents;
  const fail = () => {
    if (closing || popup.isDestroyed()) return;
    clearTimeout(timer);
    const said = refusedAnAddress(contents);
    popup.destroy();
    if (!said) failed();
  };
  const timer = setTimeout(fail, POPUP_ANSWER_MS);
  const answered = () => clearTimeout(timer);
  popup.on("close", () => {
    closing = true;
    answered();
  });
  popup.on("closed", answered);
  contents.on("did-navigate", answered);
  contents.on("did-start-navigation", (_event, url, inPlace, isMainFrame) => {
    if (isMainFrame && !inPlace) current = url;
  });
  contents.on("did-redirect-navigation", (_event, url, _in, isMainFrame) => {
    if (isMainFrame) current = url;
  });
  contents.on(
    "did-fail-load",
    (_event, code, _description, url, isMainFrame) => {
      if (!isMainFrame || code === -3) return;
      if (current === null || url === current) fail();
    },
  );
  contents.on("render-process-gone", fail);
  contents.on("did-stop-loading", () => {
    if (!popup.isDestroyed() && contents.getURL() === "") fail();
  });
}
