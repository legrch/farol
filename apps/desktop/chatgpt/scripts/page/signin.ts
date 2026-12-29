export const SIGN_IN_RETURN_SENTINEL = "farol-sign-in-return-to-farol";

const SIGN_IN_BANNER_ID = "farol-sign-in-banner";

// Injected on every finish-load of the sign-in surface's main frame only
// (never a popup, and CSP does not apply to code injected this way — it
// runs directly in the page's V8 context via the same channel DevTools
// uses, not as a parsed <script> or inline-style attribute). Idempotent:
// a reload or SPA navigation calls this again and it leaves an existing
// banner alone.
export function signInBannerScript(title: string): string {
  const bannerId = JSON.stringify(SIGN_IN_BANNER_ID);
  const titleText = JSON.stringify(title);
  const sentinel = JSON.stringify(SIGN_IN_RETURN_SENTINEL);
  return `(() => {
    if (document.getElementById(${bannerId})) return;
    const bar = document.createElement("div");
    bar.id = ${bannerId};
    bar.setAttribute("role", "banner");
    bar.style.cssText = "position:fixed;right:16px;bottom:16px;z-index:2147483647;display:flex;align-items:center;gap:10px;max-width:calc(100vw - 32px);padding:6px 6px 6px 12px;background:#111216;color:#f7f7f8;font:12px -apple-system,BlinkMacSystemFont,sans-serif;border:1px solid #333;border-radius:10px;box-shadow:0 4px 16px rgba(0,0,0,.35);box-sizing:border-box;";
    const label = document.createElement("span");
    label.textContent = ${titleText};
    label.style.cssText = "overflow:hidden;text-overflow:ellipsis;white-space:nowrap;";
    const returnButton = document.createElement("button");
    returnButton.type = "button";
    returnButton.textContent = "Return to Farol";
    returnButton.style.cssText = "flex:none;border:1px solid #4a4a52;border-radius:6px;padding:5px 12px;background:#1d1c21;color:#f7f7f8;font:inherit;cursor:pointer;";
    returnButton.addEventListener("click", () => {
      console.log(${sentinel});
    });
    bar.append(label, returnButton);
    document.documentElement.appendChild(bar);
  })()`;
}

// Idempotent removal, used when the same window transitions out of the
// sign-in surface (e.g. straight into a task) without ever closing.
export function signInBannerRemovalScript(): string {
  const bannerId = JSON.stringify(SIGN_IN_BANNER_ID);
  return `(() => {
    const bar = document.getElementById(${bannerId});
    if (bar) bar.remove();
  })()`;
}
