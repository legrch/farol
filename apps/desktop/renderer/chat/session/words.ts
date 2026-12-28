export const SIGN_IN_PAGE_NOT_READY =
  "The ChatGPT page was not ready. Open ChatGPT, let it finish loading, then check sign-in again.";
export function signInOpenSaid(setupDone: boolean): string {
  return `Sign-in is already open in ChatGPT. Finish there${setupDone ? "" : ", then check it in Setup"}.`;
}
/** Why the ChatGPT page was not opened for the owner. */
export function openBrowserRefusal(code: string | null): string | null {
  if (code === "CHATGPT_SIGN_IN_IN_PROGRESS") return signInOpenSaid(false);
  if (code === "CHATGPT_ROUTE_UNAVAILABLE") return SIGN_IN_PAGE_NOT_READY;
  return null;
}
