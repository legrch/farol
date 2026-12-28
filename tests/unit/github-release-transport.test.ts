import { afterEach, describe, expect, it, vi } from "vitest";
import {
  createGithubUpdateTransport,
  type HttpsResponse,
  type OpenHttps,
} from "../../src/modules/release/infra/native/transport";
import { GITHUB_RELEASES_API } from "../../src/modules/release/domain/github";

// All responses are scripted in memory. No test makes a GitHub or other network request.
const manifestAsset =
  "https://github.com/legrch/farol/releases/download/v0.1.1/farol-release.json";
const cdn =
  "https://release-assets.githubusercontent.com/opaque?signature=fixture";

function response(
  statusCode: number,
  chunks: readonly Uint8Array[] = [],
  headers: Record<string, string> = {},
  complete = true,
): HttpsResponse {
  return {
    statusCode,
    headers,
    body: {
      async *[Symbol.asyncIterator]() {
        for (const chunk of chunks) yield chunk;
      },
    },
    complete: () => complete,
    destroy: vi.fn(),
  };
}

function scripted(...replies: HttpsResponse[]): OpenHttps {
  const next = [...replies];
  return vi.fn(async () => {
    const reply = next.shift();
    if (!reply) throw new Error("unexpected network request");
    return reply;
  });
}

function transport(openHttps: OpenHttps = scripted()) {
  return { instance: createGithubUpdateTransport({ openHttps }) };
}

describe("GitHub release feed URL policy (pure scripted responses)", () => {
  it("reads only the new catalogue and its pinned manifest redirect", async () => {
    const openHttps = scripted(
      response(200, [Buffer.from("[]")]),
      response(302, [], { location: cdn }),
      response(200, [Buffer.from('{"repository":"legrch/farol"}')]),
    );
    const { instance } = transport(openHttps);
    expect(await instance.fetchJson(GITHUB_RELEASES_API, 1024)).toMatchObject({
      ok: true,
      value: { value: [], finalUrl: GITHUB_RELEASES_API, redirects: [] },
    });
    expect(await instance.fetchJson(manifestAsset, 1024)).toMatchObject({
      ok: true,
      value: {
        value: { repository: "legrch/farol" },
        finalUrl: cdn,
        redirects: [manifestAsset, cdn],
      },
    });
    expect(vi.mocked(openHttps).mock.calls.map(([url]) => url)).toEqual([
      "https://api.github.com/repos/legrch/farol/releases?per_page=100",
      manifestAsset,
      cdn,
    ]);
  });

  it.each([
    "https://api.github.com/repos/legrch/farol-releases/releases?per_page=100",
    "https://api.github.com/repos/legrch/farol/releases/latest",
    "https://api.github.com/repos/other/farol/releases?per_page=100",
    "https://github.com/legrch/farol-releases/releases/download/v0.1.1/farol-release.json",
    "https://github.com/legrch/farol-releases/releases/download/v0.1.1/Farol-0.1.1-darwin-arm64.zip",
    "https://github.com/other/farol/releases/download/v0.1.1/file.zip",
    "https://github.com/legrch/other/releases/download/v0.1.1/file.zip",
    "https://github.com/legrch/farol/releases/download/v0.1.1/file.zip?override=old",
  ])("refuses retired and foreign URLs before any IO (%s)", async (url) => {
    const openHttps = scripted();
    const { instance } = transport(openHttps);
    expect(await instance.fetchJson(url, 1024)).toMatchObject({
      ok: false,
      reason: "invalid_url",
    });
    expect(openHttps).not.toHaveBeenCalled();
  });

  it("refuses a new-feed redirect back to the old asset repository", async () => {
    const openHttps = scripted(
      response(302, [], {
        location: manifestAsset.replace("/farol/", "/farol-releases/"),
      }),
    );
    const { instance } = transport(openHttps);
    expect(await instance.fetchJson(manifestAsset, 1024)).toMatchObject({
      ok: false,
      reason: "redirect",
    });
    expect(openHttps).toHaveBeenCalledTimes(1);
  });
});

describe("GitHub HTTPS transport", () => {
  it.each(["opening", "streaming"] as const)(
    "cancels the owned %s request and asks for nothing more",
    async (phase) => {
      let reached!: () => void;
      const started = new Promise<void>((resolve) => {
        reached = resolve;
      });
      let release!: () => void;
      let seenSignal: AbortSignal | undefined;
      const network: OpenHttps = vi.fn(
        async (_url, _headers, _timeout, signal) => {
          seenSignal = signal;
          const stopped = new Promise<never>((_resolve, reject) => {
            release = () => reject(new Error("fixture cancelled"));
            signal?.addEventListener("abort", release, { once: true });
          });
          if (phase === "opening") {
            reached();
            return stopped;
          }
          return {
            ...response(200),
            body: {
              async *[Symbol.asyncIterator]() {
                yield Buffer.from("partial");
                reached();
                await stopped;
              },
            },
            complete: () => false,
          };
        },
      );
      const { instance } = transport(network);
      const reading = instance.fetchJson(GITHUB_RELEASES_API, 100);
      await started;
      instance.cancelPending?.();
      const cancelledByTransport = seenSignal?.aborted === true;
      // Also settle the scripted response on RED.
      release();
      const result = await reading;
      expect(cancelledByTransport).toBe(true);
      expect(result).toMatchObject({
        ok: false,
        certainty: "known",
      });
      expect(await instance.fetchJson(GITHUB_RELEASES_API, 100)).toMatchObject({
        ok: false,
      });
      expect(network).toHaveBeenCalledTimes(1);
    },
  );

  it("fetches bounded pinned API JSON without credentials", async () => {
    const openHttps = scripted(
      response(200, [Buffer.from('[{"tag_name":"v0.1.1"}]')]),
    );
    const { instance } = transport(openHttps);
    expect(await instance.fetchJson(GITHUB_RELEASES_API, 1024)).toMatchObject({
      ok: true,
      value: {
        value: [{ tag_name: "v0.1.1" }],
        finalUrl: GITHUB_RELEASES_API,
        redirects: [],
      },
    });
    expect(openHttps).toHaveBeenCalledTimes(1);
    const [url, headers, timeout] = vi.mocked(openHttps).mock.calls[0]!;
    expect(url).toBe(GITHUB_RELEASES_API);
    expect(timeout).toBe(30_000);
    expect(Object.keys(headers).map((key) => key.toLowerCase())).not.toContain(
      "authorization",
    );
    expect(Object.keys(headers).map((key) => key.toLowerCase())).not.toContain(
      "cookie",
    );
  });

  it("accepts one pinned asset-to-CDN redirect and rejects API, foreign or repeated redirects", async () => {
    const good = transport(
      scripted(
        response(302, [], { location: cdn }),
        response(200, [Buffer.from("{}")]),
      ),
    ).instance;
    expect(await good.fetchJson(manifestAsset, 1024)).toMatchObject({
      ok: true,
      value: { value: {}, finalUrl: cdn, redirects: [manifestAsset, cdn] },
    });
    const apiRedirect = transport(
      scripted(response(302, [], { location: cdn })),
    ).instance;
    expect(
      await apiRedirect.fetchJson(GITHUB_RELEASES_API, 1024),
    ).toMatchObject({
      ok: false,
      reason: "redirect",
      certainty: "known",
    });
    const foreign = transport(
      scripted(response(302, [], { location: "https://evil.example/asset" })),
    ).instance;
    expect(await foreign.fetchJson(manifestAsset, 1024)).toMatchObject({
      ok: false,
      reason: "redirect",
    });
    const repeated = transport(
      scripted(
        response(302, [], { location: cdn }),
        response(302, [], { location: cdn }),
      ),
    ).instance;
    expect(await repeated.fetchJson(manifestAsset, 1024)).toMatchObject({
      ok: false,
      reason: "redirect",
    });
  });

  it("rejects foreign inputs without opening a socket", async () => {
    const openHttps = scripted();
    const { instance } = transport(openHttps);
    expect(
      await instance.fetchJson(
        "https://api.github.com/repos/other/repo/releases",
        100,
      ),
    ).toMatchObject({ ok: false, reason: "invalid_url" });
    expect(
      await instance.fetchJson(
        "http://github.com/legrch/farol/releases/download/v1/farol-release.json",
        100,
      ),
    ).toMatchObject({ ok: false, reason: "invalid_url" });
    expect(openHttps).not.toHaveBeenCalled();
  });

  it("bounds content length and measured streaming bytes", async () => {
    const announced = transport(
      scripted(response(200, [], { "content-length": "999" })),
    ).instance;
    expect(await announced.fetchJson(GITHUB_RELEASES_API, 4)).toMatchObject({
      ok: false,
      kind: "oversize",
      reason: "limit",
    });
    const streamed = transport(
      scripted(response(200, [Buffer.from("ab"), Buffer.from("cde")])),
    ).instance;
    expect(await streamed.fetchJson(GITHUB_RELEASES_API, 4)).toMatchObject({
      ok: false,
      kind: "oversize",
      reason: "limit",
    });
  });

  it("classifies incomplete streams and transport failures without retry", async () => {
    const incomplete = transport(
      scripted(response(200, [Buffer.from("partial")], {}, false)),
    ).instance;
    expect(await incomplete.fetchJson(GITHUB_RELEASES_API, 100)).toMatchObject({
      ok: false,
      kind: "interrupted",
      certainty: "known",
    });
    const openHttps = vi.fn(async () => {
      throw new Error("offline");
    });
    const failed = transport(openHttps).instance;
    expect(await failed.fetchJson(GITHUB_RELEASES_API, 100)).toMatchObject({
      ok: false,
      kind: "network_failure",
      certainty: "known",
    });
    expect(openHttps).toHaveBeenCalledTimes(1);
    const rateLimited = transport(scripted(response(429))).instance;
    expect(await rateLimited.fetchJson(GITHUB_RELEASES_API, 100)).toMatchObject(
      { ok: false, reason: "http_status" },
    );
  });

  it("rejects a completed response whose declared length differs from measured bytes", async () => {
    const json = transport(
      scripted(response(200, [Buffer.from("{}")], { "content-length": "3" })),
    ).instance;
    expect(await json.fetchJson(GITHUB_RELEASES_API, 100)).toMatchObject({
      ok: false,
      kind: "interrupted",
      reason: "content_length",
    });
  });
});

// Each of these has one cause and one thing to do; "check your connection" is
// neither for any of them.
describe("why a request stopped", () => {
  afterEach(() => vi.restoreAllMocks());
  const now = Date.UTC(2026, 11, 24, 12);
  const hour = 60 * 60_000;
  const limited = (status: number, headers: Record<string, string> = {}) =>
    scripted(response(status, [], headers));

  it.each([
    [429, { "retry-after": "90" }, now + 90_000],
    [
      403,
      {
        "x-ratelimit-remaining": "0",
        "x-ratelimit-reset": String(now / 1000 + 600),
      },
      now + 600_000,
    ],
    // No time given: GitHub asks for at least a minute.
    [403, {}, now + 60_000],
    // A time farther than an hour is not waited for.
    [429, { "retry-after": "86400" }, now + hour],
    [
      403,
      { "x-ratelimit-remaining": "0", "x-ratelimit-reset": "1" },
      now + 60_000,
    ],
  ])("is GitHub's limit for %d %o", async (status, headers, retryAt) => {
    vi.spyOn(Date, "now").mockReturnValue(now);
    const json = transport(limited(status, headers));
    expect(
      await json.instance.fetchJson(GITHUB_RELEASES_API, 100),
    ).toMatchObject({ ok: false, kind: "rate_limited", retryAt });
  });

  it("is a withdrawn release for a file GitHub no longer has", async () => {
    for (const replies of [
      [response(404)],
      [response(302, [], { location: cdn }), response(404)],
    ]) {
      const instance = transport(scripted(...replies)).instance;
      expect(await instance.fetchJson(manifestAsset, 100)).toMatchObject({
        ok: false,
        kind: "release_withdrawn",
      });
    }
    // A missing catalogue is no withdrawn release.
    const catalogue = transport(limited(404)).instance;
    expect(await catalogue.fetchJson(GITHUB_RELEASES_API, 100)).toMatchObject({
      ok: false,
      kind: "network_failure",
    });
    // The file host answers 403 for an expired address, not for a limit.
    const expired = transport(
      scripted(response(302, [], { location: cdn }), response(403)),
    ).instance;
    expect(await expired.fetchJson(manifestAsset, 100)).toMatchObject({
      ok: false,
      kind: "network_failure",
    });
  });
});
