import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { z } from "zod";
import { adoptionChannel } from "../../apps/desktop/update/adoption";
import { Retained } from "../../apps/desktop/update/record";
import {
  increasingRelease,
  retainedBuildRelation,
  retainedReadyReclaimable,
} from "../../apps/desktop/update/stage";
import {
  discoverGithubUpdate,
  findGithubReleaseManifest,
  parseGithubReleaseManifest,
  parseRetainedGithubReleaseManifest,
} from "../../src/modules/release/app/github-release";
import {
  GITHUB_RELEASE_PAGES,
  MAX_MANIFEST_BYTES,
  MAX_RELEASES_JSON_BYTES,
  type GithubReleasePorts,
} from "../../src/modules/release/domain/github";
import {
  compareReleaseVersions,
  versionBelongsToChannel,
} from "../../src/modules/release/domain/version";

// Replays the language-neutral table of the rules that choose an update. Go
// replays the same file, so what a row means is stated in its `about` and this
// runner adds no expectation of its own. No network, no profile, no package.

const document = { json: z.unknown().optional(), text: z.string().optional() };
const Channel = z.enum(["stable", "owner-beta"]);
const Refusal = z.enum([
  "network_failure",
  "interrupted",
  "oversize",
  "rate_limited",
  "release_withdrawn",
  "disk_full",
  "download_timed_out",
  "stage_unavailable",
]);
const Answer = z.strictObject({
  url: z.string(),
  ...document,
  finalUrl: z.string().optional(),
  redirects: z.array(z.string()).optional(),
  refusal: Refusal.optional(),
  retryAt: z.number().optional(),
  threw: z.literal(true).optional(),
});
const Table = z.strictObject({
  schema: z.literal("farol.release-selection-cases/1"),
  about: z.array(z.string()),
  values: z.record(z.string(), z.unknown()),
  versions: z.array(
    z.strictObject({
      left: z.string(),
      right: z.string(),
      order: z.number().nullable(),
    }),
  ),
  channels: z.array(
    z.strictObject({ version: z.string(), holds: z.array(Channel) }),
  ),
  manifests: z.array(
    z.strictObject({ name: z.string(), ...document, expect: z.string() }),
  ),
  searches: z.array(
    z.strictObject({
      name: z.string(),
      find: z.enum(["newer", "own"]),
      installed: z.strictObject({
        version: z.string(),
        buildVersion: z.string(),
      }),
      channel: Channel,
      answers: z.array(Answer),
      expect: z.record(z.string(), z.unknown()),
    }),
  ),
  records: z.array(
    z.strictObject({
      name: z.string(),
      ...document,
      running: z.strictObject({
        version: z.string(),
        buildVersion: z.string(),
        updateChannel: z.enum(["github-stable", "github-owner-beta"]),
        buildId: z.string(),
        sourceCommit: z.string(),
        sourceTreeDigest: z.string(),
        artifact: z.string(),
      }),
      downloading: z.boolean(),
      expect: z.record(z.string(), z.unknown()),
    }),
  ),
});

const Use = z.strictObject({
  use: z.string(),
  set: z.record(z.string(), z.unknown()).optional(),
  drop: z.array(z.string()).optional(),
});
const Repeat = z.strictObject({
  repeat: z.unknown(),
  count: z.number(),
  id: z.number(),
});

const raw = z
  .looseObject({ values: z.record(z.string(), z.unknown()) })
  .parse(
    JSON.parse(
      readFileSync(
        new URL("../fixtures/release-selection-cases.json", import.meta.url),
        "utf8",
      ),
    ),
  );

/** Replace names, changed values and repeats. A misspelled name fails. */
function resolve(node: unknown): unknown {
  if (typeof node === "string" && node.startsWith("$")) {
    const name = node.slice(1);
    if (!(name in raw.values)) throw new Error(`no value ${node}`);
    return resolve(raw.values[name]);
  }
  if (Array.isArray(node))
    return node.flatMap((entry: unknown) => {
      const repeat = Repeat.safeParse(entry);
      if (!repeat.success) return [resolve(entry)];
      const { repeat: value, count, id } = repeat.data;
      return Array.from({ length: count }, (_, index) => ({
        ...(resolve(value) as object),
        id: id + index,
      }));
    });
  if (node === null || typeof node !== "object") return node;
  const use = Use.safeParse(node);
  if (use.success) {
    const value = {
      ...(resolve(`$${use.data.use}`) as object),
      ...(resolve(use.data.set ?? {}) as object),
    };
    return Object.fromEntries(
      Object.entries(value).filter(([key]) => !use.data.drop?.includes(key)),
    );
  }
  return Object.fromEntries(
    Object.entries(node).map(([key, value]) => [key, resolve(value)]),
  );
}

const table = Table.parse(resolve({ ...raw, values: {} }));

type Document = Readonly<{ json?: unknown; text?: string | undefined }>;
/** The value of a document, as its reader parses it; throws when it is cut. */
const parsed = (from: Document): unknown =>
  from.text === undefined ? from.json : JSON.parse(from.text);

/** The transport for one search: the answers in their order, and no other. */
function scripted(answers: readonly z.infer<typeof Answer>[]) {
  const left = [...answers];
  const fetchJson: GithubReleasePorts["fetchJson"] = async (url, maxBytes) => {
    const answer = left.shift();
    if (!answer) throw new Error(`unexpected request ${url}`);
    expect(url).toBe(answer.url);
    expect(maxBytes).toBe(
      GITHUB_RELEASE_PAGES.includes(url)
        ? MAX_RELEASES_JSON_BYTES
        : MAX_MANIFEST_BYTES,
    );
    if (answer.threw) throw new Error("scripted");
    if (answer.refusal)
      return {
        ok: false,
        kind: answer.refusal,
        ...(answer.retryAt === undefined ? {} : { retryAt: answer.retryAt }),
      };
    let value: unknown;
    try {
      value = parsed(answer);
    } catch {
      // What the transport answers for a document that is no JSON.
      return { ok: false, kind: "network_failure" };
    }
    return {
      ok: true,
      value: {
        value,
        finalUrl: answer.finalUrl ?? url,
        redirects: answer.redirects ?? [],
      },
    };
  };
  return { fetchJson, left };
}

const refused = (found: { code: string; retryAt?: number }) => ({
  code: found.code,
  ...(found.retryAt === undefined ? {} : { retryAt: found.retryAt }),
});

/** What startup decides about a ready record, in the order it decides. */
function readmitted(row: (typeof table.records)[number]) {
  const { running } = row;
  let retained;
  try {
    retained = Retained.parse(parsed(row));
  } catch {
    return { code: "UPDATE_RECORD_INVALID" };
  }
  const manifest = parseRetainedGithubReleaseManifest(retained);
  if (!manifest.ok) return { code: "UPDATE_RETAINED_MANIFEST_INVALID" };
  const order = compareReleaseVersions(manifest.value.version, running.version);
  const superseded = retainedReadyReclaimable({
    fromReady: true,
    retained,
    hasDownloadIntent: row.downloading,
    repository: manifest.value.repository,
    channel: manifest.value.channel,
    expectedChannel: adoptionChannel(running),
    relation: retainedBuildRelation({
      order,
      manifest: manifest.value,
      running,
      installedDigest: running.artifact,
    }),
  });
  if (superseded) return { superseded: true };
  return increasingRelease(
    order,
    manifest.value.buildVersion,
    running.buildVersion,
  )
    ? { offered: true }
    : { code: "UPDATE_RETAINED_VERSION_MISMATCH" };
}

describe("the shared rules that choose an update", () => {
  it.each(table.versions)("orders $left and $right", (row) => {
    expect(compareReleaseVersions(row.left, row.right)).toBe(row.order);
    expect(compareReleaseVersions(row.right, row.left)).toBe(
      row.order === null ? null : 0 - row.order,
    );
  });

  it.each(table.channels)("the channels of $version", (row) => {
    expect(
      Channel.options.filter((channel) =>
        versionBelongsToChannel(row.version, channel),
      ),
    ).toEqual(row.holds);
  });

  it.each(table.manifests)("manifest: $name", (row) => {
    const manifest = parsed(row);
    const feed = parseGithubReleaseManifest(manifest);
    const kept = parseRetainedGithubReleaseManifest({
      schema: "farol.ready-update/1",
      handle: "archive",
      manifest,
      operation: null,
    });
    const refusal =
      row.expect === "published"
        ? null
        : row.expect === "retained"
          ? "invalid_manifest"
          : row.expect;
    expect(feed).toEqual(
      refusal === null
        ? { ok: true, value: manifest }
        : { ok: false, code: refusal },
    );
    expect(kept).toEqual(
      ["published", "retained"].includes(row.expect)
        ? { ok: true, value: manifest }
        : { ok: false, code: "invalid_manifest" },
    );
  });

  it.each(table.searches)("search: $name", async (row) => {
    const transport = scripted(row.answers);
    if (row.find === "own") {
      const found = await findGithubReleaseManifest(
        row.installed,
        row.channel,
        transport,
      );
      expect(found.ok ? { own: found.value } : refused(found)).toEqual(
        row.expect,
      );
    } else {
      const found = await discoverGithubUpdate(
        row.installed,
        row.channel,
        transport,
      );
      expect(
        !found.ok
          ? refused(found)
          : found.value
            ? { candidate: found.value }
            : { none: true },
      ).toEqual(row.expect);
    }
    expect(transport.left).toEqual([]);
  });

  it.each(table.records)("record: $name", (row) => {
    expect(readmitted(row)).toEqual(row.expect);
  });
});
