import { describe, expect, it } from "vitest";
import { discoverGithubUpdate } from "../../../src/modules/release/app/github-release.ts";
import { answer, recordedHeaders, releaseList } from "./github.mjs";

const digest = (letter) => letter.repeat(64);
const manifest = {
  schema: "farol.github-release/1",
  repository: "legrch/farol",
  channel: "stable",
  product: "Farol",
  bundleId: "io.github.legrch.farol",
  version: "0.5.35",
  buildVersion: "90",
  sourceCommit: "a".repeat(40),
  sourceTreeDigest: digest("b"),
  buildId: digest("c"),
  artifactSha256: digest("d"),
  archiveSha256: digest("e"),
  archiveName: "Farol-0.5.35-darwin-arm64.zip",
  archiveSize: 10,
  platform: "darwin",
  arch: "arm64",
  signing: "unsigned",
  notarized: false,
  sourceDirty: false,
};
// The members of a real answer that say where a thing is or what it is.
const real = [
  {
    id: 7,
    url: "https://api.github.com/repos/legrch/farol/releases/7",
    html_url: "https://github.com/legrch/farol/releases/tag/v0.5.34",
    tag_name: "v0.5.34",
    draft: false,
    prerelease: false,
    author: { login: "legrch" },
    body: "Notes",
    assets: [
      {
        id: 8,
        name: "farol-release.json",
        size: 805,
        state: "uploaded",
        browser_download_url:
          "https://github.com/legrch/farol/releases/download/v0.5.34/farol-release.json",
      },
    ],
  },
];
const recorded = {
  list: real,
  api: { server: "github.com" },
  site: {},
  asset: {},
};
const next = {
  tag: "v0.5.35",
  listed: true,
  notes: "A journey",
  files: [
    { name: manifest.archiveName, path: "/zip", size: 10, sha256: digest("e") },
    {
      name: "farol-release.json",
      path: "/json",
      size: 700,
      sha256: digest("f"),
    },
  ],
};
const ask = (host, url, releases = [next], method = "GET") =>
  answer({ host, method, url }, { recorded, releases });
const LIST = "/repos/legrch/farol/releases?per_page=100";

describe("the local GitHub of the real update", () => {
  it("offers a release that the updater's own search admits", async () => {
    const found = await discoverGithubUpdate(
      { version: "0.5.34", buildVersion: "89" },
      "stable",
      {
        async fetchJson(url) {
          const asked = new URL(url);
          const got = ask(asked.host, asked.pathname + asked.search);
          if (got.status === 200)
            return {
              ok: true,
              value: {
                value: JSON.parse(got.body),
                finalUrl: url,
                redirects: [],
              },
            };
          const final = got.headers.location;
          const moved = new URL(final);
          expect(ask(moved.host, moved.pathname + moved.search).file.name).toBe(
            "farol-release.json",
          );
          return {
            ok: true,
            value: {
              value: manifest,
              finalUrl: final,
              redirects: [url, final],
            },
          };
        },
      },
    );
    expect(found).toMatchObject({
      ok: true,
      value: { manifest: { version: "0.5.35" }, notes: "A journey" },
    });
  });

  it("lists the real releases alone until one is published here", () => {
    const list = (releases) =>
      JSON.parse(ask("api.github.com", LIST, releases).body);
    expect(list([{ ...next, listed: false }])).toEqual(real);
    expect(list([next]).map((release) => release.tag_name)).toEqual([
      "v0.5.35",
      "v0.5.34",
    ]);
    expect(() => releaseList(real, [{ ...next, tag: "v0.5.34" }])).toThrow(
      "RELEASE_ALREADY_PUBLIC",
    );
  });

  it("answers nothing that an updater has no reason to ask", () => {
    for (const [host, url, method] of [
      ["api.github.com", "/user"],
      ["github.com", LIST],
      [
        "github.com",
        "/legrch/farol/releases/download/v0.5.36/farol-release.json",
      ],
      ["github.com", "/legrch/farol/releases/download/v0.5.35/other"],
      ["release-assets.githubusercontent.com", "/other"],
      ["example.com", LIST],
      ["api.github.com", LIST, "POST"],
    ])
      expect(ask(host, url, [next], method).status).toBe(404);
  });

  it("keeps the recorded headers but those of one transfer", () => {
    expect(
      recordedHeaders(
        "HTTP/1.1 302 Found\r\nlocation: https://x/\r\n\r\nHTTP/1.1 200 OK\r\nDate: now\r\nContent-Length: 5\r\nX-Ms-Version: 2018-11-09\r\nContent-Type: application/zip\r\n\r\n",
      ),
    ).toEqual({
      "x-ms-version": "2018-11-09",
      "content-type": "application/zip",
    });
  });
});
