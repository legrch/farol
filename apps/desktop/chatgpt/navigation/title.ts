export const DEFAULT_ROUTE_TITLE = "ChatGPT · Farol";

/** The title a route shows unless it was given its own. */
export function routeTitle(configured: string | undefined): string {
  return configured ?? DEFAULT_ROUTE_TITLE;
}

type RouteTitlePorts = Readonly<{
  // The route's own write: the title it shows from now on.
  remember: (title: string) => void;
  surface: () => Readonly<{
    isDestroyed: () => boolean;
    setTitle: (title: string) => void;
  }> | null;
}>;

/** Remembers the title, and shows it on the window if one is still alive. */
export function applyRouteTitle(title: string, ports: RouteTitlePorts): void {
  ports.remember(title);
  const surface = ports.surface();
  if (surface && !surface.isDestroyed()) {
    surface.setTitle(title);
  }
}
