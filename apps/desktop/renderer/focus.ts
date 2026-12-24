// What a screen reader can name, when the focus has to rest on it.
const holders = "section, article, dialog, header, nav, main, form, li";

/**
 * Keeps the keyboard's place: a focused control that goes away or is dimmed
 * leaves the focus on what held it, never at the start of the page. A press is
 * the owner's own choice of place and is left alone.
 */
export function keepFocus(root: HTMLElement): () => void {
  const page = root.ownerDocument;
  // The focused element and what held it, nearest first.
  let trail: HTMLElement[] = [];
  // A control dimmed while focused, to be given the focus back.
  let dimmed: { control: HTMLElement; holder: HTMLElement } | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;

  function focused(event: FocusEvent) {
    if (!(event.target instanceof HTMLElement)) return;
    if (event.target !== dimmed?.holder) dimmed = null;
    trail = [];
    for (
      let node: HTMLElement | null = event.target;
      node && node !== root;
      node = node.parentElement
    )
      trail.push(node);
  }
  function pressed(event: Event) {
    dimmed = null;
    // A press on the focused control, or its label, moves the focus nowhere.
    const control = trail[0];
    const { target } = event;
    if (
      control &&
      target instanceof Node &&
      [control, ...((control as HTMLInputElement).labels ?? [])].some((part) =>
        part.contains(target),
      )
    )
      return;
    trail = [];
  }
  function settle() {
    timer = undefined;
    const active = page.activeElement;
    const lost = active === null || active === page.body;
    if (
      dimmed?.control.isConnected &&
      !dimmed.control.matches(":disabled") &&
      (lost || active === dimmed.holder)
    ) {
      const { control } = dimmed;
      dimmed = null;
      control.focus({ preventScroll: true });
      return;
    }
    const control = trail[0];
    if (!lost || !control) return;
    const gone = !control.isConnected || control.closest("[hidden]") !== null;
    const off = !gone && control.matches(":disabled");
    if (!gone && !off) return;
    const holder =
      trail
        .slice(1)
        .find(
          (node) =>
            node.isConnected &&
            !node.closest("[hidden]") &&
            node.matches(holders),
        ) ??
      root.querySelector<HTMLElement>("main") ??
      root;
    if (!holder.hasAttribute("tabindex")) holder.tabIndex = -1;
    holder.focus({ preventScroll: true });
    if (off) dimmed = { control, holder };
  }
  // After React's effects, which may have placed the focus themselves.
  function later() {
    timer ??= setTimeout(settle, 0);
  }
  const observer = new MutationObserver(later);
  observer.observe(root, {
    subtree: true,
    childList: true,
    attributes: true,
    attributeFilter: ["disabled", "hidden"],
  });
  root.addEventListener("focusin", focused);
  root.addEventListener("focusout", later);
  root.addEventListener("pointerdown", pressed, true);
  return () => {
    observer.disconnect();
    clearTimeout(timer);
    root.removeEventListener("focusin", focused);
    root.removeEventListener("focusout", later);
    root.removeEventListener("pointerdown", pressed, true);
  };
}
