import type { BrowserWindow, WebContents } from "electron";
import { isChatGptPage } from "../../../../apps/desktop/chat/policy";
import type { LiveRoute } from "./live";
import { protectsManualMessages } from "./options";
import { installManualAppGateScript } from "./scripts";

// The gate a protected surface puts before the owner's own messages: none
// leaves without the required app. It is proven for one exact document; an
// answer about an earlier one is stale and decides nothing.

export type GateResult = "installed" | "failed" | "stale";

// The page's own answer: only true means that the gate is there.
function install(contents: WebContents, appName: string): Promise<unknown> {
  return contents.executeJavaScript(installManualAppGateScript(appName), true);
}

/** Installs the gate in the route's own page. */
export async function gateRoutePage(
  live: LiveRoute,
  contents: WebContents,
): Promise<GateResult> {
  const generation = live.documentGeneration();
  const url = contents.getURL();
  const installed = await installInRoutePage(live, contents);
  if (
    !live.owns(contents) ||
    live.documentGeneration() !== generation ||
    contents.getURL() !== url
  ) {
    return "stale";
  }
  return installed ? "installed" : "failed";
}

async function installInRoutePage(
  live: LiveRoute,
  contents: WebContents,
): Promise<boolean> {
  const { options } = live;
  if (!protectsManualMessages(options)) return live.owns(contents);
  const appName = options.requiredAppName;
  if (
    appName === undefined ||
    (live.owns(contents) && !isChatGptPage(contents.getURL(), options.homeUrl))
  ) {
    return true;
  }
  if (!live.owns(contents)) return false;
  try {
    return (await install(contents, appName)) === true;
  } catch {
    return false;
  }
}

// What the route knows of a popup it has adopted.
export type PopupBook = Readonly<{
  has: (popup: BrowserWindow) => boolean;
  generation: (popup: BrowserWindow) => number | undefined;
}>;

/** Installs the gate in a popup's page. */
export async function gatePopupPage(
  live: LiveRoute,
  book: PopupBook,
  popup: BrowserWindow,
): Promise<GateResult> {
  const generation = book.generation(popup) ?? 0;
  const contents = popup.webContents;
  const url = contents.getURL();
  const installed = await installInPopupPage(live, book, popup);
  if (
    !book.has(popup) ||
    popup.isDestroyed() ||
    book.generation(popup) !== generation ||
    contents.getURL() !== url
  ) {
    return "stale";
  }
  return installed ? "installed" : "failed";
}

async function installInPopupPage(
  { options }: LiveRoute,
  book: PopupBook,
  popup: BrowserWindow,
): Promise<boolean> {
  if (!protectsManualMessages(options))
    return book.has(popup) && !popup.isDestroyed();
  const appName = options.requiredAppName;
  if (appName === undefined) return true;
  if (!book.has(popup) || popup.isDestroyed()) return false;
  const contents = popup.webContents;
  // Identity-provider and MFA pages are never modified. If that popup returns
  // to a ChatGPT-owned page, the full-navigation hide keeps it invisible until
  // this exact gate has been installed there.
  if (!isChatGptPage(contents.getURL(), options.homeUrl)) return true;
  try {
    return (
      (await install(contents, appName)) === true &&
      book.has(popup) &&
      !popup.isDestroyed()
    );
  } catch {
    return false;
  }
}
