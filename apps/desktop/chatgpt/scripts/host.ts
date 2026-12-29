/** The path a cancellation binds: the page's origin and path, no trailing slash. */
export function cancelBindingPath(url: string): string | null {
  try {
    const parsed = new URL(url);
    return `${parsed.origin}${parsed.pathname}`.replace(/\/+$/u, "");
  } catch {
    return null;
  }
}
