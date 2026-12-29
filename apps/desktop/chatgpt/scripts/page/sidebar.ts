// ChatGPT owns its sidebar. Ask its own visible control to collapse once per
// document; never hide provider content or keep toggling after the owner opens it.
export function collapseChatGptSidebarScript(): string {
  return `(() => {
    if (globalThis.__farolDefaultSidebarInitialized) return;
    globalThis.__farolDefaultSidebarInitialized = true;
    const labels = new Set(["Close sidebar", "Collapse sidebar", "Hide sidebar"]);
    const openLabels = new Set(["Open sidebar", "Show sidebar", "Expand sidebar"]);
    const cancelKey = "__farolDefaultSidebarCollapse";
    const previous = globalThis[cancelKey];
    if (typeof previous === "function") previous();
    const deadline = Date.now() + 12000;
    let lastAttempt = 0;
    let stopped = false;
    let timer;
    const ownerInputKinds = ["pointerdown", "pointerover", "pointermove", "keydown"];
    const ownerInput = (event) => { if (event.isTrusted) stop(); };
    const stop = () => {
      if (stopped) return;
      stopped = true;
      clearInterval(timer);
      for (const kind of ownerInputKinds) document.removeEventListener(kind, ownerInput, true);
      if (globalThis[cancelKey] === stop) delete globalThis[cancelKey];
    };
    globalThis[cancelKey] = stop;
    for (const kind of ownerInputKinds) document.addEventListener(kind, ownerInput, true);
    timer = setInterval(() => {
      if (stopped) return;
      if (Date.now() > deadline) { stop(); return; }
      const close = [...document.querySelectorAll("button[aria-label]")].find(
        (candidate) => (labels.has(candidate.getAttribute("aria-label")) ||
            (candidate.getAttribute("aria-label") === "Toggle sidebar" &&
              (candidate.getAttribute("aria-expanded") === "true" ||
                candidate.closest?.('aside,nav,[data-testid="sidebar"],#stage-sidebar,#stage-slideover-sidebar')))) &&
          candidate.getAttribute("aria-expanded") !== "false" &&
          candidate.getClientRects().length > 0 &&
          !candidate.disabled
      );
      if (!close) {
        // ChatGPT currently calls this control "Show sidebar" and omits
        // aria-expanded. Stop after the first successful collapse; otherwise
        // a human's next click is immediately undone by this timer.
        const open = [...document.querySelectorAll("button[aria-label]")].some(
          (candidate) => openLabels.has(candidate.getAttribute("aria-label")) &&
            candidate.getClientRects().length > 0
        );
        if (open || lastAttempt > 0) stop();
        return;
      }
      // The first click can happen before ChatGPT hydrates its handler. Only
      // stop once its own controls confirm that the sidebar actually closed.
      if (Date.now() - lastAttempt < 500) return;
      lastAttempt = Date.now();
      close.click();
      // A synchronous provider update ends this timer immediately. Hydration
      // may still need a later tick, but any owner input cancels that retry.
      const collapsed = [...document.querySelectorAll("button[aria-label]")].some(
        (candidate) => openLabels.has(candidate.getAttribute("aria-label")) &&
          candidate.getClientRects().length > 0
      );
      if (collapsed) stop();
    }, 250);
  })()`;
}
