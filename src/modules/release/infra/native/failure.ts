import type { PortFailure } from "../../domain/github";

export type TransportFailure = PortFailure &
  Readonly<{
    certainty: "known" | "unknown";
    reason:
      | "invalid_url"
      | "redirect"
      | "http_status"
      | "network"
      | "cancelled"
      | "invalid_json"
      | "content_length"
      | "content_encoding"
      | "stream"
      | "limit";
  }>;
export type TransportResult<T> =
  Readonly<{ ok: true; value: T }> | TransportFailure;

export function fail(
  kind: PortFailure["kind"],
  reason: TransportFailure["reason"],
  certainty: "known" | "unknown" = "known",
  retryAt?: number,
): TransportFailure {
  return {
    ok: false,
    kind,
    reason,
    certainty,
    ...(retryAt === undefined ? {} : { retryAt }),
  };
}

export function header(
  value: string | readonly string[] | undefined,
): string | null {
  return typeof value === "string" ? value : null;
}
