export const SIGN_IN_PAGE_NOT_READY =
  "The ChatGPT page was not ready. Open ChatGPT, let it finish loading, then check sign-in again.";
export function signInOpenSaid(setupDone: boolean): string {
  return `Sign-in is already open in ChatGPT. Finish there${setupDone ? "" : ", then check it in Setup"}.`;
}
