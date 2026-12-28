/** The clock time from which a limit that ends at `retryAt` no longer holds:
 * rounded up, since a request before the end does nothing. */
export function limitEndTime(retryAt: number): string {
  return new Date(Math.ceil(retryAt / 60_000) * 60_000).toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
  });
}
