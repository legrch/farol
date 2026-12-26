import { describe, expect, it, vi } from "vitest";
import {
  findGithubReleaseManifest,
  packageMatchesRelease,
  parseGithubReleaseManifest,
  parseRetainedGithubReleaseManifest,
} from "../../src/modules/release/app/github-release";
import {
  GITHUB_RELEASES_API,
  GITHUB_RELEASE_REPOSITORY,
  RETAINED_GITHUB_RELEASE_REPOSITORY,
  type GithubReleasePorts,
  type ReleaseManifest,
  type RetainedReleaseManifest,
  type RetainedReleaseRecord,
} from "../../src/modules/release/domain/github";
import { signedCases } from "../support/signed-cases";
import { compareReleaseVersions } from "../../src/modules/release/domain/version";

// GitHub-shaped fixtures exercise source policy only; they do not prove live GitHub or installed updates.
const digest = (character: string) => character.repeat(64);
const sourceCommit = "a".repeat(40);
const version = "0.1.1";
const tag = `v${version}`;
const archiveName = `Farol-${version}-darwin-arm64.zip`;
const assetUrl = (name: string, releaseTag = tag) =>
  `https://github.com/legrch/farol/releases/download/${releaseTag}/${name}`;
const manifest: ReleaseManifest = {
  schema: "farol.github-release/1",
  repository: "legrch/farol",
  channel: "stable",
  product: "Farol",
  bundleId: "io.github.legrch.farol",
  version,
  buildVersion: "2",
  sourceCommit,
  sourceTreeDigest: digest("b"),
  buildId: digest("c"),
  artifactSha256: digest("d"),
  archiveSha256: digest("e"),
  archiveName,
  archiveSize: 10,
  platform: "darwin",
  arch: "arm64",
  signing: "unsigned",
  notarized: false,
  sourceDirty: false,
};

function release(overrides: Record<string, unknown> = {}) {
  return {
    tag_name: tag,
    html_url: `https://github.com/legrch/farol/releases/tag/${tag}`,
    draft: false,
    prerelease: false,
    assets: [
      {
        name: "farol-release.json",
        browser_download_url: assetUrl("farol-release.json"),
        size: 900,
        state: "uploaded",
      },
      {
        name: archiveName,
        browser_download_url: assetUrl(archiveName),
        size: 10,
        state: "uploaded",
      },
    ],
    ...overrides,
  };
}

function ports(
  releases: unknown = [release()],
  document: unknown = manifest,
): GithubReleasePorts {
  return {
    fetchJson: vi.fn(async (url) => ({
      ok: true as const,
      value: {
        value: url === GITHUB_RELEASES_API ? releases : document,
        finalUrl: url,
        redirects: [],
      },
    })),
    verifyPackage: vi.fn(async () => ({
      ok: true as const,
      value: {
        identity: {
          product: "Farol",
          bundleId: "io.github.legrch.farol",
          version,
          buildVersion: "2",
          updateChannel: "github-stable",
          buildId: digest("c"),
          sourceCommit,
          sourceTreeDigest: digest("b"),
          artifactSha256: digest("d"),
          signing: "unsigned",
          notarized: false,
        },
        stagedAppPath: "/fixture/stage/Farol.app",
        stagingRoot: "/fixture/stage",
      },
    })),
  };
}

let draftId = 1000;
function drafts(count: number) {
  return Array.from({ length: count }, () =>
    release({ id: (draftId += 1), draft: true }),
  );
}

// The catalogue before and after one change that lands right after the first
// page was served.
function moving(before: unknown[], after: unknown[]): GithubReleasePorts {
  const pages = (all: unknown[]) => paged(all.slice(0, 100), all.slice(100));
  const first = pages(before);
  const then = pages(after);
  let asked = 0;
  return {
    ...first,
    fetchJson: vi.fn(async (url, maximum) =>
      (asked++ ? then : first).fetchJson(url, maximum),
    ),
  };
}

// The catalogue as GitHub serves it, one page per URL. Every other URL answers
// the manifest.
function paged(...served: unknown[][]): GithubReleasePorts {
  return {
    ...ports(),
    fetchJson: vi.fn(async (url) => {
      const page =
        url === GITHUB_RELEASES_API
          ? 1
          : url.startsWith(`${GITHUB_RELEASES_API}&page=`)
            ? Number(url.slice(`${GITHUB_RELEASES_API}&page=`.length))
            : 0;
      return {
        ok: true as const,
        value: {
          value: page ? (served[page - 1] ?? []) : manifest,
          finalUrl: url,
          redirects: [],
        },
      };
    }),
  };
}

/** The published manifest of the running release, as adoption asks for it. */
const lookUp = (source: GithubReleasePorts) =>
  findGithubReleaseManifest({ version, buildVersion: "2" }, "stable", source);

describe("new release and retained manifest boundaries", () => {
  const historical: RetainedReleaseManifest = {
    ...manifest,
    repository: RETAINED_GITHUB_RELEASE_REPOSITORY,
  };
  const target = {
    digest: manifest.artifactSha256,
    version: manifest.version,
    buildId: manifest.buildId,
  };
  const record: RetainedReleaseRecord = {
    schema: "farol.ready-update/1",
    handle: "exact-local-archive",
    manifest: historical,
    operation: { target },
  };

  it("pins the producer and live parser to the new repository", () => {
    expect(GITHUB_RELEASE_REPOSITORY).toBe("legrch/farol");
    expect(GITHUB_RELEASES_API).toBe(
      "https://api.github.com/repos/legrch/farol/releases?per_page=100",
    );
    expect(parseGithubReleaseManifest(manifest)).toEqual({
      ok: true,
      value: manifest,
    });
    expect(parseGithubReleaseManifest(historical)).toEqual({
      ok: false,
      code: "invalid_manifest",
    });
  });

  it.each(["legrch/other", "other/farol", "other/farol-releases"])(
    "refuses arbitrary retained repositories (%s)",
    (repository) => {
      expect(
        parseRetainedGithubReleaseManifest({
          ...record,
          manifest: { ...historical, repository },
        }),
      ).toEqual({ ok: false, code: "invalid_manifest" });
    },
  );

  it.each([manifest, historical])(
    "decodes the exact retained operation without rewriting its repository ($repository)",
    (document) => {
      const snapshot = structuredClone(document);
      expect(
        parseRetainedGithubReleaseManifest({ ...record, manifest: document }),
      ).toEqual({ ok: true, value: snapshot });
      expect(document).toEqual(snapshot);
    },
  );

  it.each(["digest", "version", "buildId"] as const)(
    "refuses a retained manifest from a different operation %s",
    (field) => {
      expect(
        parseRetainedGithubReleaseManifest({
          ...record,
          operation: { target: { ...target, [field]: "mismatched" } },
        }),
      ).toEqual({ ok: false, code: "release_mismatch" });
    },
  );

  it("binds unfinished preparation and every supplied target to the same manifest", () => {
    expect(
      parseRetainedGithubReleaseManifest({
        ...record,
        operation: null,
        preparation: { target },
      }),
    ).toEqual({ ok: true, value: historical });
    expect(
      parseRetainedGithubReleaseManifest({
        ...record,
        preparation: { target: { ...target, digest: digest("f") } },
      }),
    ).toEqual({ ok: false, code: "release_mismatch" });
  });

  it("decodes an archive-only Ready record for local package reverification", async () => {
    const decoded = parseRetainedGithubReleaseManifest({
      ...record,
      operation: null,
    });
    if (!decoded.ok) throw new Error("missing retained manifest");
    const verified = await ports().verifyPackage(record.handle, decoded.value);
    if (!verified.ok) throw new Error("missing fixture package");
    expect(packageMatchesRelease(verified.value.identity, decoded.value)).toBe(
      true,
    );
    expect(
      packageMatchesRelease(
        { ...verified.value.identity, buildId: digest("f") },
        decoded.value,
      ),
    ).toBe(false);
  });

  it("requires the retained record schema and a bounded existing handle", () => {
    for (const handle of ["", "x".repeat(4097)])
      expect(parseRetainedGithubReleaseManifest({ ...record, handle })).toEqual(
        { ok: false, code: "invalid_manifest" },
      );
    expect(
      parseRetainedGithubReleaseManifest({
        ...record,
        schema: "other" as RetainedReleaseRecord["schema"],
      }),
    ).toEqual({ ok: false, code: "invalid_manifest" });
  });

  it.each([
    { ...historical, sourceDirty: true },
    { ...historical, archiveName: "foreign.zip" },
    { ...historical, archiveSize: 2_147_483_649 },
    { ...historical, unexpected: true },
  ])("retains strict validation for historical manifests", (document) => {
    expect(
      parseRetainedGithubReleaseManifest({ ...record, manifest: document }),
    ).toEqual({ ok: false, code: "invalid_manifest" });
  });
});

describe("a signed release as a local record", () => {
  it.each(signedCases.manifests)("$name", ({ read, set, drop }) => {
    const document: Record<string, unknown> = {
      ...signedCases.manifest,
      ...set,
    };
    if (drop) delete document[drop];
    const record = {
      schema: "farol.ready-update/1" as const,
      handle: "retained",
      manifest: document,
      operation: null,
    };
    const decoded = parseRetainedGithubReleaseManifest(
      record,
      signedCases.team,
    );
    expect(decoded).toEqual(
      read
        ? { ok: true, value: document }
        : { ok: false, code: "invalid_manifest" },
    );
    // This build has no publisher, and the feed is never asked for one here.
    expect(parseRetainedGithubReleaseManifest(record).ok).toBe(false);
    expect(parseGithubReleaseManifest(document).ok).toBe(false);
    if (decoded.ok)
      expect(
        packageMatchesRelease(
          {
            ...decoded.value,
            updateChannel: "github-stable",
          } as unknown as Parameters<typeof packageMatchesRelease>[0],
          decoded.value,
        ),
      ).toBe(false);
  });
});

describe("GitHub release version policy", () => {
  it("compares semantic versions, including numeric prerelease fields", () => {
    expect(compareReleaseVersions("0.2.0", "0.1.99")).toBe(1);
    expect(
      compareReleaseVersions("0.1.1-owner.beta.10", "0.1.1-owner.beta.2"),
    ).toBe(1);
    expect(compareReleaseVersions("0.1.1", "0.1.1-owner.beta.10")).toBe(1);
    expect(compareReleaseVersions("01.0.0", "1.0.0")).toBeNull();
  });
});

describe("the release catalogue behind the lookup", () => {
  it.each([
    ["the first", [release({ id: 1 }), ...drafts(99)], drafts(1)],
    ["a later", drafts(100), [release({ id: 1 })]],
  ])(
    "reads past a full page before it selects the release on %s page",
    async (_where, first, second) => {
      const source = paged(first, second);
      expect(await lookUp(source)).toEqual({ ok: true, value: manifest });
      expect(
        vi.mocked(source.fetchJson).mock.calls.map(([url]) => url),
      ).toEqual([
        GITHUB_RELEASES_API,
        `${GITHUB_RELEASES_API}&page=2`,
        GITHUB_RELEASES_API,
        assetUrl("farol-release.json"),
      ]);
    },
  );

  it("does not trust pages that moved between two requests", async () => {
    const newer = release({ id: 1 });
    const older = drafts(150);
    // Entry 100 is the only one to find; a removal above it moves it onto the
    // first page after that page was read, so neither page shows it.
    const listed = [...older.slice(0, 100), newer, ...older.slice(100)];
    const published = [...drafts(1), ...older];
    for (const source of [
      moving(listed, [...listed.slice(0, 5), ...listed.slice(6)]),
      // A publication moves the last entry of the first page onto the second.
      moving(older, published),
    ])
      expect(await lookUp(source)).toEqual({
        ok: false,
        code: "release_catalogue_incomplete",
      });
  });

  it("refuses a paged entry that cannot be told apart", async () => {
    const source = paged(drafts(100), [release()]);
    expect(await lookUp(source)).toEqual({
      ok: false,
      code: "invalid_release_metadata",
    });
  });

  it("does not claim a complete catalogue that is still full at the last page", async () => {
    const source = paged(...Array.from({ length: 11 }, () => drafts(100)));
    expect(await lookUp(source)).toEqual({
      ok: false,
      code: "release_catalogue_incomplete",
    });
    expect(source.fetchJson).toHaveBeenCalledTimes(10);
  });

  it.each([
    [
      "old release in the new catalogue",
      [
        release({
          html_url: `https://github.com/legrch/farol-releases/releases/tag/${tag}`,
        }),
      ],
      manifest,
      "invalid_release_metadata",
    ],
    [
      "old manifest under new asset paths",
      [release()],
      { ...manifest, repository: "legrch/farol-releases" },
      "invalid_manifest",
    ],
    [
      "missing manifest",
      [release({ assets: [release().assets[1]] })],
      manifest,
      "missing_asset",
    ],
    [
      "duplicate archive",
      [release({ assets: [...release().assets, release().assets[1]] })],
      manifest,
      "wrong_provenance",
    ],
    [
      "incomplete upload",
      [
        release({
          assets: release().assets.map((asset) => ({ ...asset, state: "new" })),
        }),
      ],
      manifest,
      "wrong_provenance",
    ],
    [
      "duplicate version",
      [release(), release()],
      manifest,
      "invalid_release_metadata",
    ],
    [
      "malformed release",
      [release({ tag_name: "latest" })],
      manifest,
      "invalid_release_metadata",
    ],
    [
      "wrong repository",
      [
        release({
          html_url: "https://github.com/other/repo/releases/tag/v0.1.1",
        }),
      ],
      manifest,
      "invalid_release_metadata",
    ],
    [
      "wrong asset",
      [
        release({
          assets: [
            {
              name: archiveName,
              browser_download_url: "https://evil.example/archive.zip",
              size: 10,
              state: "uploaded",
            },
          ],
        }),
      ],
      manifest,
      "wrong_provenance",
    ],
    [
      "wrong version",
      [release()],
      {
        ...manifest,
        version: "0.1.2",
        archiveName: "Farol-0.1.2-darwin-arm64.zip",
      },
      "release_mismatch",
    ],
    [
      "wrong platform",
      [release()],
      { ...manifest, arch: "x64" },
      "invalid_manifest",
    ],
    [
      "dirty source",
      [release()],
      { ...manifest, sourceDirty: true },
      "invalid_manifest",
    ],
    [
      "oversize archive",
      [release()],
      { ...manifest, archiveSize: 2_147_483_649 },
      "invalid_manifest",
    ],
  ])("rejects %s", async (_label, releases, document, code) => {
    expect(await lookUp(ports(releases, document))).toEqual({
      ok: false,
      code,
    });
  });

  it.each(["farol-release.json", archiveName])(
    "rejects old or foreign ownership of %s before fetching a manifest",
    async (name) => {
      for (const repository of [
        "legrch/farol-releases",
        "other/farol",
        "legrch/other",
      ]) {
        const source = ports([
          release({
            assets: release().assets.map((asset) =>
              asset.name === name
                ? {
                    ...asset,
                    browser_download_url: `https://github.com/${repository}/releases/download/${tag}/${name}`,
                  }
                : asset,
            ),
          }),
        ]);
        expect(await lookUp(source)).toEqual({
          ok: false,
          code: "wrong_provenance",
        });
        expect(source.fetchJson).toHaveBeenCalledTimes(1);
      }
    },
  );

  it("rejects foreign API response, redirect and transport failure", async () => {
    const wrong = {
      ...ports(),
      fetchJson: vi.fn(async () => ({
        ok: true as const,
        value: {
          value: [release()],
          finalUrl: "https://evil.example/releases",
          redirects: [],
        },
      })),
    };
    expect(await lookUp(wrong)).toEqual({
      ok: false,
      code: "wrong_provenance",
    });
    const failed = {
      ...ports(),
      fetchJson: vi.fn(async () => ({
        ok: false as const,
        kind: "network_failure" as const,
      })),
    };
    expect(await lookUp(failed)).toEqual({
      ok: false,
      code: "network_failure",
    });
    expect(failed.fetchJson).toHaveBeenCalledExactlyOnceWith(
      GITHUB_RELEASES_API,
      4_194_304,
    );
  });

  it("rejects manifest asset redirects outside GitHub's release CDN", async () => {
    const source = ports();
    const redirected = {
      ...source,
      fetchJson: vi.fn(async (url: string) => ({
        ok: true as const,
        value: {
          value: url === GITHUB_RELEASES_API ? [release()] : manifest,
          finalUrl:
            url === GITHUB_RELEASES_API ? url : "https://evil.example/manifest",
          redirects:
            url === GITHUB_RELEASES_API
              ? []
              : [url, "https://evil.example/manifest"],
        },
      })),
    };
    expect(await lookUp(redirected)).toEqual({
      ok: false,
      code: "wrong_provenance",
    });
  });
});

describe("published manifest lookup for first-launch adoption", () => {
  const installed = { version, buildVersion: "2" };

  it("selects the single release of the exact installed version and its manifest", async () => {
    const source = ports([
      release({
        tag_name: "v0.1.0",
        html_url: "https://github.com/legrch/farol/releases/tag/v0.1.0",
        assets: [],
      }),
      release(),
    ]);
    expect(
      await findGithubReleaseManifest(installed, "stable", source),
    ).toEqual({ ok: true, value: manifest });
    expect(source.fetchJson).toHaveBeenNthCalledWith(
      1,
      GITHUB_RELEASES_API,
      4_194_304,
    );
    expect(source.fetchJson).toHaveBeenNthCalledWith(
      2,
      assetUrl("farol-release.json"),
      16_384,
    );
  });

  it("skips a draft and reports an unpublished version as not found", async () => {
    expect(
      await findGithubReleaseManifest(
        installed,
        "stable",
        ports([release({ draft: true }), release()]),
      ),
    ).toEqual({ ok: true, value: manifest });
    for (const releases of [[], [release({ draft: true })]]) {
      const source = ports(releases);
      expect(
        await findGithubReleaseManifest(installed, "stable", source),
      ).toEqual({
        ok: false,
        code: "release_not_found",
      });
      expect(source.fetchJson).toHaveBeenCalledTimes(1);
    }
    expect(
      await findGithubReleaseManifest(
        { version: "0.2.0", buildVersion: "2" },
        "stable",
        ports(),
      ),
    ).toEqual({ ok: false, code: "release_not_found" });
  });

  it("refuses a duplicate exact version as ambiguous", async () => {
    const source = ports([release(), release()]);
    expect(
      await findGithubReleaseManifest(installed, "stable", source),
    ).toEqual({
      ok: false,
      code: "invalid_release_metadata",
    });
    expect(source.fetchJson).toHaveBeenCalledTimes(1);
  });

  it("does not select a release of another channel", async () => {
    const source = ports();
    expect(
      await findGithubReleaseManifest(installed, "owner-beta", source),
    ).toEqual({ ok: false, code: "release_not_found" });
    expect(source.fetchJson).toHaveBeenCalledTimes(1);
  });

  it("rejects an installed build number that the published manifest does not carry", async () => {
    expect(
      await findGithubReleaseManifest(
        { version, buildVersion: "3" },
        "stable",
        ports(),
      ),
    ).toEqual({ ok: false, code: "release_mismatch" });
    expect(
      await findGithubReleaseManifest(
        { version, buildVersion: "0" },
        "stable",
        ports(),
      ),
    ).toEqual({ ok: false, code: "invalid_installed_version" });
  });

  it("rejects a manifest of another channel than the one asked for", async () => {
    const beta = "0.1.1-owner.beta.1";
    const betaTag = `v${beta}`;
    const betaArchive = `Farol-${beta}-darwin-arm64.zip`;
    const betaRelease = release({
      tag_name: betaTag,
      html_url: `https://github.com/legrch/farol/releases/tag/${betaTag}`,
      prerelease: true,
      assets: [
        {
          name: "farol-release.json",
          browser_download_url: assetUrl("farol-release.json", betaTag),
          size: 900,
          state: "uploaded",
        },
        {
          name: betaArchive,
          browser_download_url: assetUrl(betaArchive, betaTag),
          size: 10,
          state: "uploaded",
        },
      ],
    });
    const betaManifest = {
      ...manifest,
      channel: "owner-beta",
      version: beta,
      archiveName: betaArchive,
    };
    expect(
      await findGithubReleaseManifest(
        { version: beta, buildVersion: "2" },
        "owner-beta",
        ports([betaRelease], betaManifest),
      ),
    ).toEqual({ ok: true, value: betaManifest });
    expect(
      await findGithubReleaseManifest(
        { version: beta, buildVersion: "2" },
        "owner-beta",
        ports([betaRelease], { ...betaManifest, channel: "stable" }),
      ),
    ).toMatchObject({ ok: false });
  });

  it("finds the installed release past a full first page", async () => {
    expect(
      await findGithubReleaseManifest(
        installed,
        "stable",
        paged(drafts(100), [release({ id: 1 })]),
      ),
    ).toEqual({ ok: true, value: manifest });
  });

  it("rejects foreign provenance for the catalogue and for the manifest", async () => {
    const wrongCatalogue = {
      ...ports(),
      fetchJson: vi.fn(async () => ({
        ok: true as const,
        value: {
          value: [release()],
          finalUrl: "https://evil.example/releases",
          redirects: [],
        },
      })),
    };
    expect(
      await findGithubReleaseManifest(installed, "stable", wrongCatalogue),
    ).toEqual({ ok: false, code: "wrong_provenance" });
    const wrongManifest = {
      ...ports(),
      fetchJson: vi.fn(async (url: string) => ({
        ok: true as const,
        value: {
          value: url === GITHUB_RELEASES_API ? [release()] : manifest,
          finalUrl:
            url === GITHUB_RELEASES_API ? url : "https://evil.example/manifest",
          redirects:
            url === GITHUB_RELEASES_API
              ? []
              : [url, "https://evil.example/manifest"],
        },
      })),
    };
    expect(
      await findGithubReleaseManifest(installed, "stable", wrongManifest),
    ).toEqual({ ok: false, code: "wrong_provenance" });
  });

  it("reports a transport failure without a result", async () => {
    const failed = {
      ...ports(),
      fetchJson: vi.fn(async () => {
        throw new Error("offline");
      }),
    };
    expect(
      await findGithubReleaseManifest(installed, "stable", failed),
    ).toEqual({
      ok: false,
      code: "network_failure",
    });
  });
});

describe("newer release manifest format", () => {
  const newer = { ...manifest, schema: "farol.github-release/2" };

  it.each([
    ["a /2 manifest", newer],
    ["a /2 manifest with extra keys", { ...newer, signature: "x", extra: [1] }],
    ["a /2 manifest with nothing else", { schema: "farol.github-release/2" }],
    ["a /1000 manifest", { schema: "farol.github-release/1000" }],
    ["a /9999 manifest", { schema: "farol.github-release/9999" }],
  ])("reports %s as a newer release format", (_name, document) => {
    expect(parseGithubReleaseManifest(document)).toEqual({
      ok: false,
      code: "release_format_newer",
    });
  });

  it.each([
    ["a leading zero", "farol.github-release/02"],
    ["version zero", "farol.github-release/0"],
    ["a leading space", " farol.github-release/2"],
    ["a trailing space", "farol.github-release/2 "],
    ["a trailing newline", "farol.github-release/2\n"],
    ["a five digit number", "farol.github-release/10000"],
    ["a non digit", "farol.github-release/2a"],
    ["no number", "farol.github-release/"],
    ["another product", "other.github-release/2"],
    ["another case", "Farol.github-release/2"],
    ["a negative number", "farol.github-release/-2"],
  ])("keeps a schema with %s an invalid manifest", (_name, schema) => {
    expect(parseGithubReleaseManifest({ ...manifest, schema })).toEqual({
      ok: false,
      code: "invalid_manifest",
    });
  });

  it.each([2, null, undefined, ["farol.github-release/2"], {}])(
    "keeps a non-string schema %j an invalid manifest",
    (schema) => {
      expect(parseGithubReleaseManifest({ ...manifest, schema })).toEqual({
        ok: false,
        code: "invalid_manifest",
      });
    },
  );

  it("keeps a /1 field violation and a non-object an invalid manifest", () => {
    expect(
      parseGithubReleaseManifest({ ...manifest, signing: "developer-id" }),
    ).toEqual({ ok: false, code: "invalid_manifest" });
    expect(parseGithubReleaseManifest([newer])).toEqual({
      ok: false,
      code: "invalid_manifest",
    });
    expect(parseGithubReleaseManifest("farol.github-release/2")).toEqual({
      ok: false,
      code: "invalid_manifest",
    });
  });

  it("does not make the retained decoder accept or reclassify a newer format", () => {
    expect(
      parseRetainedGithubReleaseManifest({
        schema: "farol.ready-update/1",
        handle: "exact-local-archive",
        manifest: newer,
        operation: null,
      }),
    ).toEqual({ ok: false, code: "invalid_manifest" });
  });

  it("aborts on malformed release metadata before any manifest is fetched", async () => {
    const source = ports([release({ tag_name: "not-a-tag" }), release()]);
    expect(await lookUp(source)).toEqual({
      ok: false,
      code: "invalid_release_metadata",
    });
    expect(source.fetchJson).toHaveBeenCalledTimes(1);
  });

  it("does not adopt a release whose manifest is a newer format", async () => {
    expect(await lookUp(ports([release()], newer))).toEqual({
      ok: false,
      code: "release_format_newer",
    });
  });
});

describe("staged package identity", () => {
  it("matches retained staged packages by build version and owner-beta update channel", () => {
    const betaManifest = {
      ...manifest,
      channel: "owner-beta" as const,
      version: "0.1.1-owner.beta.1",
      archiveName: "Farol-0.1.1-owner.beta.1-darwin-arm64.zip",
    };
    const packageIdentity = {
      product: betaManifest.product,
      bundleId: betaManifest.bundleId,
      version: betaManifest.version,
      buildVersion: betaManifest.buildVersion,
      updateChannel: "github-owner-beta",
      buildId: betaManifest.buildId,
      sourceCommit: betaManifest.sourceCommit,
      sourceTreeDigest: betaManifest.sourceTreeDigest,
      artifactSha256: betaManifest.artifactSha256,
      signing: betaManifest.signing,
      notarized: betaManifest.notarized,
    };
    expect(packageMatchesRelease(packageIdentity, betaManifest)).toBe(true);
    expect(
      packageMatchesRelease(packageIdentity, betaManifest, signedCases.team),
    ).toBe(false);
    expect(
      packageMatchesRelease(
        { ...packageIdentity, buildVersion: "1" },
        betaManifest,
      ),
    ).toBe(false);
    expect(
      packageMatchesRelease(
        { ...packageIdentity, updateChannel: "local-preview-only" },
        betaManifest,
      ),
    ).toBe(false);
    expect(
      packageMatchesRelease(
        { ...packageIdentity, updateChannel: "github-stable" },
        betaManifest,
      ),
    ).toBe(false);
  });
});
