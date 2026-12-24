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
      | "timeout"
      | "invalid_json"
      | "content_length"
      | "content_encoding"
      | "stream"
      | "limit"
      | "private_state"
      | "stage_cleanup"
      | "invalid_handle"
      | "stage_capacity"
      | "disk_full"
      | "verification";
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

/** A write found no room: the disk or the user's quota is used up. */
export function diskFull(error: unknown): boolean {
  const code = (error as NodeJS.ErrnoException | null)?.code;
  return code === "ENOSPC" || code === "EDQUOT";
}

export function header(
  value: string | readonly string[] | undefined,
): string | null {
  return typeof value === "string" ? value : null;
}
