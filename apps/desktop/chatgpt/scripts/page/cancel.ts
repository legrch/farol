import { stopControlSelectors } from "../selectors";
import { activityProbe } from "./probes";

// A cancellation is bound to one document and one main-frame path. The path
// is the whole address of the page (origin and path, no query or fragment), not
// the canonical conversation address: that one is null for a custom GPT, a
// project conversation, the home page and a new chat, which would then all
// "match" one another. The first script reads the path and stamps the window
// in one step, out of sight on `window`; every later script requires both, so
// a single-page navigation (the path moves) and a reload (the stamp is gone)
// each leave a script refusing instead of acting on another page.
const cancelDocumentKey = 'Symbol.for("farol.cancel.document")';
const cancelSpentKey = 'Symbol.for("farol.cancel.spent")';
// The page-turn epoch of this window: a counter that only increases. Every turn
// advances the route's counter when it begins. A turn that begins while a Cancel
// is in flight stamps the new value here before its first effect on the page, and
// a Cancel stamps the one it holds; nothing clears it, so "no turn" is never a
// value of its own. A window that never saw a stamp reads 0. The click script cannot see the main
// process's idea of the turn, so it reads this one.
const cancelTurnKey = 'Symbol.for("farol.cancel.turn")';
const pageTurnExpression = `(Object.prototype.hasOwnProperty.call(window, ${cancelTurnKey}) ? window[${cancelTurnKey}] : 0)`;

/** Marks this window with the page-turn epoch `epoch`; it never moves back. */
export function stampTurnScript(epoch: number): string {
  return `(() => {
  if (${pageTurnExpression} < ${JSON.stringify(epoch)}) Object.defineProperty(window, ${cancelTurnKey}, { value: ${JSON.stringify(epoch)}, configurable: true });
  return true;
})()`;
}
const cancelPathExpression =
  '(location.origin + location.pathname).replace(/\\/+$/u, "")';

// Stamps the window with `token` and answers the path it is on, but only
// while the page is still on `expectedPath`: the path the caller captured when
// the Cancel started, or the one the turn in flight relies on. A page on any
// other path is refused untouched (`navigated`), before any stamp. The path is
// never read from the page here, so a navigation between the start of the
// Cancel and this script cannot become the binding.
//
// The page-turn epoch is bound the same way: a page already marked with a
// later epoch than the Cancel started on belongs to a later turn and is
// refused untouched. A page marked with an earlier epoch, or never marked (a
// new document), is marked with the Cancel's: the epoch only moves up, and
// every later script requires the page to read exactly that value.
export function cancelBindScript(
  expectedPath: string,
  token: string,
  epoch: number,
): string {
  return `(() => {
  const path = ${cancelPathExpression};
  if (path !== ${JSON.stringify(expectedPath)}) return { navigated: true };
  const pageEpoch = ${pageTurnExpression};
  if (pageEpoch > ${JSON.stringify(epoch)}) return { navigated: true };
  if (pageEpoch < ${JSON.stringify(epoch)}) Object.defineProperty(window, ${cancelTurnKey}, { value: ${JSON.stringify(epoch)}, configurable: true });
  Object.defineProperty(window, ${cancelDocumentKey}, { value: ${JSON.stringify(token)}, configurable: true });
  return { bound: true, path };
})()`;
}

// The page's own refusal: the path, the stamp or the page-turn epoch differs,
// so this is not the document and turn the cancellation was bound to. Nothing
// is touched.
const cancelDocumentGuard = (
  path: string,
  documentToken: string,
  epoch: number,
): string =>
  `${cancelPathExpression} !== ${JSON.stringify(path)} || window[${cancelDocumentKey}] !== ${JSON.stringify(documentToken)} || ${pageTurnExpression} !== ${JSON.stringify(epoch)}`;

// Clicks the stop control only while the page is still the bound document,
// still carries the page-turn epoch the Cancel started on (`epoch`; a Cancel
// that started with no turn in flight holds the epoch of the last one, so a
// successor that came and went is a different epoch), this attempt has not
// been used and `expiresAt` (wall-clock ms) has not passed. The checks run inside the renderer, immediately before the click:
// the main process cannot see a navigation, a reload or a delay that happens
// after it sent the script. The attempt is spent before anything is looked
// for, so a script that runs a second time never clicks. An expired script
// answers `{ expired: true }` and a page that moved `{ navigated: true }`;
// either way nothing is touched.
export function cancelTaskScript(
  path: string,
  documentToken: string,
  attemptToken: string,
  epoch: number,
  expiresAt: number,
): string {
  return `(() => {
  if (Date.now() > ${JSON.stringify(expiresAt)}) return { expired: true };
  if (${cancelDocumentGuard(path, documentToken, epoch)}) return { navigated: true };
  if (!Object.prototype.hasOwnProperty.call(window, ${cancelSpentKey})) Object.defineProperty(window, ${cancelSpentKey}, { value: {}, configurable: true });
  const spent = window[${cancelSpentKey}];
  if (spent[${JSON.stringify(attemptToken)}] === true) return { navigated: true };
  spent[${JSON.stringify(attemptToken)}] = true;
  const visible = (element) => {
    if (!(element instanceof HTMLElement)) return false;
    const style = getComputedStyle(element);
    const box = element.getBoundingClientRect();
    return style.display !== "none" && style.visibility !== "hidden" && box.width > 0 && box.height > 0;
  };
  const stop = ${JSON.stringify([...stopControlSelectors])}
    .map((selector) => document.querySelector(selector))
    .find((element) => visible(element) && element instanceof HTMLButtonElement && !element.disabled);
  if (!(stop instanceof HTMLButtonElement)) return { activated: false };
  stop.click();
  return { activated: true };
})()`;
}

// The activity probe, for confirming a stop: another document is never an
// answer about the task that was stopped, so it says `{ navigated: true }`.
export function cancelConfirmationProbe(
  path: string,
  documentToken: string,
  epoch: number,
): string {
  return `(() => {
  if (${cancelDocumentGuard(path, documentToken, epoch)}) return { navigated: true };
  return ${activityProbe};
})()`;
}
