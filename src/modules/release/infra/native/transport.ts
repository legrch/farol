import { get as httpsGet, type RequestOptions } from "node:https";
import type { IncomingMessage } from "node:http";
import { cdnUrl, initialKind, redirected, validLimit } from "./endpoint";
import {
  fail,
  header,
  type TransportFailure,
  type TransportResult,
} from "./failure";
import { lengthFailure, statusFailure, type HttpsResponse } from "./framing";
import {
  MAX_MANIFEST_BYTES,
  MAX_RELEASES_JSON_BYTES,
  type FetchedJson,
  type GithubReleasePorts,
} from "../../domain/github";

const JSON_TIMEOUT_MS = 30_000;
const HEADERS = Object.freeze({
  "User-Agent": "Farol-Update/1",
  Accept: "application/vnd.github+json",
  "Accept-Encoding": "identity",
});

export type { HttpsResponse, TransportFailure, TransportResult };
export type OpenHttps = (
  url: string,
  headers: Readonly<Record<string, string>>,
  timeoutMs: number,
  signal: AbortSignal,
) => Promise<HttpsResponse>;

export type GithubUpdateTransport = GithubReleasePorts &
  Readonly<{
    cancelPending(): void;
    fetchJson(
      url: string,
      maxBytes: number,
    ): Promise<TransportResult<FetchedJson>>;
  }>;

async function openPinned(
  url: string,
  client: OpenHttps,
  timeoutMs: number,
  signal: AbortSignal,
): Promise<
  TransportResult<{
    response: HttpsResponse;
    finalUrl: string;
    redirects: readonly string[];
  }>
> {
  if (signal.aborted) return fail("interrupted", "cancelled");
  const kind = initialKind(url);
  if (!kind) return fail("network_failure", "invalid_url");
  let response: HttpsResponse;
  try {
    response = await client(url, HEADERS, timeoutMs, signal);
  } catch {
    return fail("network_failure", "network");
  }
  if (signal.aborted) {
    response.destroy();
    return fail("interrupted", "cancelled");
  }
  if (redirected(response.statusCode)) {
    const location = header(response.headers.location);
    response.destroy();
    if (kind !== "asset" || location === null || !cdnUrl(location))
      return fail("network_failure", "redirect");
    try {
      response = await client(location, HEADERS, timeoutMs, signal);
    } catch {
      return fail("network_failure", "network");
    }
    if (signal.aborted) {
      response.destroy();
      return fail("interrupted", "cancelled");
    }
    if (response.statusCode !== 200) {
      const refused = redirected(response.statusCode)
        ? fail("network_failure", "redirect")
        : statusFailure(response, "file_host");
      response.destroy();
      return refused;
    }
    return {
      ok: true,
      value: { response, finalUrl: location, redirects: [url, location] },
    };
  }
  if (response.statusCode !== 200) {
    const refused = statusFailure(response, kind);
    response.destroy();
    return refused;
  }
  return { ok: true, value: { response, finalUrl: url, redirects: [] } };
}

function wrap(message: IncomingMessage): HttpsResponse {
  return {
    statusCode: message.statusCode ?? 0,
    headers: message.headers,
    body: message,
    complete: () => message.complete,
    destroy: () => message.destroy(),
  };
}

// Node's HTTPS client does not follow redirects. TLS validation remains enabled.
export const openNativeHttps: OpenHttps = (url, headers, timeoutMs, signal) =>
  new Promise((resolve, reject) => {
    const options: RequestOptions = {
      method: "GET",
      headers,
      rejectUnauthorized: true,
      agent: false,
      signal,
    };
    const request = httpsGet(url, options, (response) => {
      response.once("close", () => clearTimeout(deadline));
      response.setTimeout(timeoutMs, () =>
        response.destroy(new Error("HTTPS response timeout")),
      );
      resolve(wrap(response));
    });
    const deadline = setTimeout(
      () => request.destroy(new Error("HTTPS total timeout")),
      timeoutMs,
    );
    request.setTimeout(timeoutMs, () =>
      request.destroy(new Error("HTTPS request timeout")),
    );
    request.once("error", (error) => {
      clearTimeout(deadline);
      reject(error);
    });
  });

export function createGithubUpdateTransport(
  options: Readonly<{ openHttps?: OpenHttps }> = {},
): GithubUpdateTransport {
  const client = options.openHttps ?? openNativeHttps;
  const cancellation = new AbortController();
  const { signal } = cancellation;
  return {
    cancelPending: () => cancellation.abort(),
    async fetchJson(url, maxBytes) {
      const kind = initialKind(url);
      if (
        !kind ||
        !validLimit(
          maxBytes,
          kind === "api" ? MAX_RELEASES_JSON_BYTES : MAX_MANIFEST_BYTES,
        )
      )
        return fail("network_failure", "invalid_url");
      const opened = await openPinned(url, client, JSON_TIMEOUT_MS, signal);
      if (!opened.ok) return opened;
      const { response, finalUrl, redirects } = opened.value;
      const invalidLength = lengthFailure(response, maxBytes);
      if (invalidLength) {
        response.destroy();
        return invalidLength;
      }
      let measured = 0;
      const chunks: Buffer[] = [];
      try {
        for await (const raw of response.body) {
          signal.throwIfAborted();
          const chunk = Buffer.from(raw);
          measured += chunk.length;
          if (measured > maxBytes) {
            response.destroy();
            return fail("oversize", "limit");
          }
          chunks.push(chunk);
        }
        signal.throwIfAborted();
        if (!response.complete()) return fail("interrupted", "stream");
        const declared = header(response.headers["content-length"]);
        if (declared !== null && BigInt(declared) !== BigInt(measured))
          return fail("interrupted", "content_length");
        return {
          ok: true,
          value: {
            value: JSON.parse(
              Buffer.concat(chunks).toString("utf8"),
            ) as unknown,
            finalUrl,
            redirects,
          },
        };
      } catch (error) {
        return fail(
          error instanceof SyntaxError
            ? "network_failure"
            : measured > 0
              ? "interrupted"
              : "network_failure",
          error instanceof SyntaxError ? "invalid_json" : "stream",
        );
      } finally {
        response.destroy();
      }
    },
  };
}
