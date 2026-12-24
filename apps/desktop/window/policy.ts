import type { PreviewWindowMode } from "./placement";

export type WindowAllClosedAction = "keep-running" | "quit";
export type PresentationAction =
  "show-and-focus" | "show-inactive" | "remain-hidden";
export type WindowOpenOutcome = "opened" | "failed";

type WindowOpenOptions = Readonly<{
  hasWindow: () => boolean;
  reveal: () => void;
  open: () => Promise<void>;
}>;

export class WindowOpenCoordinator {
  private opening: Promise<void> | null = null;

  ensure(options: WindowOpenOptions): Promise<void> {
    if (this.opening) return this.opening;
    if (options.hasWindow()) {
      options.reveal();
      return Promise.resolve();
    }
    const opening = Promise.resolve().then(options.open);
    const tracked = opening.finally(() => {
      if (this.opening === tracked) this.opening = null;
    });
    this.opening = tracked;
    return tracked;
  }
}

export function windowAllClosedAction(
  platform: NodeJS.Platform,
): WindowAllClosedAction {
  return platform === "darwin" ? "keep-running" : "quit";
}

export function presentationAction(
  mode: PreviewWindowMode,
): PresentationAction {
  if (mode === "hidden") return "remain-hidden";
  if (mode === "secondary-visible") return "show-inactive";
  return "show-and-focus";
}

export async function containWindowOpenFailure(
  open: () => Promise<void>,
  recover: (error: unknown) => void,
): Promise<WindowOpenOutcome> {
  try {
    await open();
    return "opened";
  } catch (error) {
    try {
      recover(error);
    } catch {
      // Best-effort UI cleanup must not turn a reopen failure into an
      // unhandled main-process rejection. The next activation may retry.
    }
    return "failed";
  }
}
