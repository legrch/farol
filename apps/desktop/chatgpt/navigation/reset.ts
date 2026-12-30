type RouteResetPorts = Readonly<{
  setEntryUrl: (url: string) => void;
  setDisposing: (disposing: boolean) => void;
  stopActivity: () => void;
  popups: () => Iterable<
    Readonly<{ isDestroyed: () => boolean; destroy: () => void }>
  >;
  // The route's own write: no popup is tracked any more.
  forgetPopups: () => void;
  surface: () => Readonly<{
    isDestroyed: () => boolean;
    destroy: () => void;
  }> | null;
  // The route's own write: no window, and the load is failed.
  release: () => void;
  changed: () => ((conversationUrl: string | null) => void) | undefined;
}>;

/**
 * Forgets the conversation: back to the home address, every popup and the
 * window destroyed while the route is marked as closing, and the owner told
 * there is no conversation.
 */
export function createRouteReset(
  homeUrl: string,
  ports: RouteResetPorts,
): () => void {
  return () => {
    ports.setEntryUrl(homeUrl);
    ports.setDisposing(true);
    ports.stopActivity();
    for (const popup of ports.popups()) {
      if (!popup.isDestroyed()) popup.destroy();
    }
    ports.forgetPopups();
    const surface = ports.surface();
    if (surface && !surface.isDestroyed()) {
      surface.destroy();
    }
    ports.release();
    ports.setDisposing(false);
    ports.changed()?.(null);
  };
}
