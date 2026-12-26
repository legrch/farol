import { constants } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { z } from "zod";
import {
  findGithubReleaseManifest,
  parseGithubReleaseManifest,
} from "../../../src/modules/release/app/github-release.ts";
import {
  FAROL_BUNDLE_ID,
  PINNED_TEAM,
  trustsTeam,
  type ReleaseManifest,
} from "../../../src/modules/release/domain/github.ts";
import type { BuildIdentity } from "../../../src/pkg/build-info/identity";
import { openLock } from "../../../src/pkg/lock/open.ts";

// First-launch adoption of a copy that was dragged into a slot rather than
// installed by the owner tool. The pure pieces live here so the ordinary
// desktop runtime (user slot, at the first update check) and the pre-ready
// startup observer (shared slot, at launch) apply the same record, the same
// build-to-manifest comparison and the same refusal codes.
//
// The record holds what the published release manifest said about this exact
// build, once. It is honestly trust on first use: it detects a corrupt or
// partial copy, the wrong version and later drift, not a deliberately tampered
// download. It is never a PromotionReceipt.

export const SHARED_SLOT = "/Applications/Farol.app";
export const ADOPTED_BASELINE_FILE = "adopted-baseline.json";

export const AdoptedBaseline = z.strictObject({
  schema: z.literal("farol.adopted-baseline/1"),
  slot: z.string().max(4096),
  userData: z.string().max(4096),
  manifest: z.unknown(),
  adoptedAt: z.string().max(64),
});

// The two records of a signed profile. Nothing here writes them. Go says who may
// follow a signed copy (apps/engine/modules/release/domain/install/signature.go); the
// start comes before Go runs, so it checks here only that the records are whole and
// belong to this slot, this profile and the publisher of this build.
export const PUBLISHER_FILE = "publisher.json";
const SHA256 = z.string().regex(/^[0-9a-f]{64}$/u);
const BUILD_VERSION = z.string().regex(/^[1-9][0-9]{0,8}$/u);
const THREE_PARTS = /^(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}$/u;
const STABLE_VERSION = z
  .string()
  .max(128)
  // Go holds each part in 64 bits.
  .refine(
    (version) =>
      THREE_PARTS.test(version) &&
      version.split(".").every((part) => BigInt(part) <= 0xffffffffffffffffn),
  );
const SignedBaseline = z.strictObject({
  schema: z.literal("farol.adopted-baseline/2"),
  slot: z.string().max(4096),
  userData: z.string().max(4096),
  version: STABLE_VERSION,
  buildVersion: BUILD_VERSION,
  buildId: SHA256,
  sourceCommit: z.string().regex(/^[0-9a-f]{40}$/u),
  sourceTreeDigest: SHA256,
  artifactSha256: SHA256,
  publisher: z.strictObject({ teamId: z.string(), bundleId: z.string() }),
  adoptedAt: z.string().max(64),
});
const PublisherRecord = z.strictObject({
  schema: z.literal("farol.publisher/1"),
  slot: z.string().max(4096),
  userData: z.string().max(4096),
  teamId: z.string(),
  bundleId: z.string(),
  version: STABLE_VERSION,
  buildVersion: BUILD_VERSION,
});
type SignedPlace = Readonly<{ slot: string; userData: string; team: string }>;

function belongsHere(
  record: Readonly<{ slot: string; userData: string }>,
  by: Readonly<{ teamId: string; bundleId: string }>,
  at: SignedPlace,
): boolean {
  return (
    record.slot === at.slot &&
    record.userData === at.userData &&
    by.bundleId === FAROL_BUNDLE_ID &&
    trustsTeam(by.teamId, at.team)
  );
}

function signedBaseline(raw: unknown, at: SignedPlace) {
  const record = SignedBaseline.safeParse(raw);
  return record.success && belongsHere(record.data, record.data.publisher, at)
    ? record.data
    : null;
}

const schemaOf = (raw: unknown): unknown =>
  typeof raw === "object" && raw !== null && "schema" in raw
    ? raw.schema
    : undefined;

const OLDER_MEMBERS = Object.keys(AdoptedBaseline.shape);
const olderBaseline = (raw: object): boolean =>
  schemaOf(raw) === "farol.adopted-baseline/1" &&
  Object.keys(raw).every((member) => OLDER_MEMBERS.includes(member));

/**
 * Refuse to go on in a profile that a signed copy used, unless its records are
 * confirmed for this build's publisher. An unsigned build confirms none.
 *
 * What says that a signed copy was here is the rule of SignedRecords.signed in
 * Go: publisher.json in any state, or a baseline that is a JSON object and not
 * the closed older form. A baseline that cannot be read says nothing, so an
 * unsigned build goes on, and readAdoptedRecord judges the file where it is
 * needed. A signed build goes on only from records that it can read.
 */
export async function confirmPublisher(input: {
  root: string;
  slot: string;
  userData: string;
  read: RecordReader;
  absent: (file: string) => Promise<boolean>;
  team?: string;
}): Promise<void> {
  const at = {
    slot: input.slot,
    userData: input.userData,
    team: input.team ?? PINNED_TEAM,
  };
  // Null is a record that is not there, undefined one that cannot be read.
  const recorded = async (name: string): Promise<object | null | undefined> => {
    const file = path.join(input.root, name);
    try {
      const raw = await input.read(file, true, () => undefined);
      if (raw === null) return (await input.absent(file)) ? null : undefined;
      return typeof raw === "object" && !Array.isArray(raw) ? raw : undefined;
    } catch {
      return undefined;
    }
  };
  const publisher = await recorded(PUBLISHER_FILE);
  const baseline = await recorded(ADOPTED_BASELINE_FILE);
  const ofPublisher = PublisherRecord.safeParse(publisher);
  if (
    (publisher !== null &&
      !(
        ofPublisher.success &&
        belongsHere(ofPublisher.data, ofPublisher.data, at)
      )) ||
    (baseline === undefined
      ? at.team !== ""
      : baseline !== null &&
        !olderBaseline(baseline) &&
        signedBaseline(baseline, at) === null)
  )
    throw new Error("UPDATE_ACCEPTED_SOURCE_UNCONFIRMED");
}

export type AdoptedExpectation = Readonly<{
  digest: string;
  version: string;
  buildId: string;
}>;
export type AdoptionChannel = "stable" | "owner-beta";
export type AdoptionOutcome<T> =
  | Readonly<{ ok: true; value: T }>
  | Readonly<{ ok: false; code: string; retryAt?: number }>;

export function adoptionChannel(
  build: Pick<BuildIdentity, "updateChannel">,
): AdoptionChannel {
  return build.updateChannel === "github-stable" ? "stable" : "owner-beta";
}

/** A dirty, unversioned or non-GitHub build can never be adopted. */
export function adoptionBuildEligible(
  build: Pick<BuildIdentity, "sourceDirty" | "buildVersion" | "updateChannel">,
): boolean {
  return (
    !build.sourceDirty &&
    !!build.buildVersion &&
    ["github-stable", "github-owner-beta"].includes(build.updateChannel)
  );
}

/** The published manifest must describe exactly the running build. */
export function manifestDescribesRunningBuild(
  manifest: ReleaseManifest,
  build: BuildIdentity,
): boolean {
  return (
    manifest.buildId === build.buildId &&
    manifest.sourceCommit === build.sourceCommit &&
    manifest.sourceTreeDigest === build.sourceTreeDigest &&
    manifest.version === build.version &&
    manifest.buildVersion === build.buildVersion &&
    manifest.channel === adoptionChannel(build)
  );
}

// True only when lstat proves the name does not exist (ENOENT). Any other
// outcome, including an existing file whose JSON content is null, is presence.
export async function recordAbsent(file: string): Promise<boolean> {
  try {
    await fs.lstat(file);
    return false;
  } catch (error) {
    return (error as NodeJS.ErrnoException).code === "ENOENT";
  }
}

export type AdoptedRecordState =
  | Readonly<{ kind: "absent" }>
  | Readonly<{ kind: "expected"; expected: AdoptedExpectation }>
  // Valid for this slot and profile but describing another published build,
  // for example a newer release dragged over the old copy. The digest is that
  // of the exact bytes, so only an unchanged record may be replaced.
  | Readonly<{ kind: "superseded"; digest: string | null }>;

type RecordReader = (
  file: string,
  privateMode: boolean,
  observeDigest: (digest: string) => void,
) => Promise<unknown | null>;

/**
 * Read and classify the adopted record. Absence needs real absence: a present
 * file holding JSON null, a record that does not parse, one with an invalid
 * manifest or one that names another slot or profile is tampered or foreign,
 * and throws UPDATE_ACCEPTED_SOURCE_UNCONFIRMED. It is never adopted over.
 */
export async function readAdoptedRecord(input: {
  file: string;
  slot: string;
  userData: string;
  build: BuildIdentity;
  read: RecordReader;
  absent: (file: string) => Promise<boolean>;
  team?: string;
}): Promise<AdoptedRecordState> {
  const unconfirmed = () => new Error("UPDATE_ACCEPTED_SOURCE_UNCONFIRMED");
  let digest: string | undefined;
  let raw: unknown | null;
  try {
    raw = await input.read(input.file, true, (value) => {
      digest = value;
    });
  } catch {
    // Real absence is null, not an error. A present record that cannot be read
    // or decoded (malformed JSON, wrong type, unsafe file) is tampered.
    throw unconfirmed();
  }
  if (raw === null) {
    if (await input.absent(input.file)) return { kind: "absent" };
    throw unconfirmed();
  }
  if (schemaOf(raw) === "farol.adopted-baseline/2") {
    // What a signed copy measured in itself. For another build it is no reason to
    // ask for a published manifest: only a signed start may replace it.
    const signed = signedBaseline(raw, {
      slot: input.slot,
      userData: input.userData,
      team: input.team ?? PINNED_TEAM,
    });
    if (
      !signed ||
      signed.version !== input.build.version ||
      signed.buildVersion !== input.build.buildVersion ||
      signed.buildId !== input.build.buildId ||
      signed.sourceCommit !== input.build.sourceCommit ||
      signed.sourceTreeDigest !== input.build.sourceTreeDigest
    )
      throw unconfirmed();
    return {
      kind: "expected",
      expected: {
        digest: signed.artifactSha256,
        version: signed.version,
        buildId: signed.buildId,
      },
    };
  }
  const record = AdoptedBaseline.safeParse(raw);
  if (!record.success) throw unconfirmed();
  const parsed = parseGithubReleaseManifest(record.data.manifest);
  if (
    !parsed.ok ||
    record.data.slot !== input.slot ||
    record.data.userData !== input.userData
  )
    throw unconfirmed();
  if (!manifestDescribesRunningBuild(parsed.value, input.build))
    return { kind: "superseded", digest: digest ?? null };
  return {
    kind: "expected",
    expected: {
      digest: parsed.value.artifactSha256,
      version: parsed.value.version,
      buildId: input.build.buildId,
    },
  };
}

/**
 * Ask the published releases which manifest describes the running build. The
 * failure codes are the closed vocabulary shown to the user and the updater.
 */
export async function resolveAdoptionManifest(input: {
  build: BuildIdentity;
  fetchJson: Parameters<typeof findGithubReleaseManifest>[2]["fetchJson"];
}): Promise<AdoptionOutcome<ReleaseManifest>> {
  let found;
  try {
    found = await findGithubReleaseManifest(
      {
        version: input.build.version,
        buildVersion: input.build.buildVersion!,
      },
      adoptionChannel(input.build),
      { fetchJson: input.fetchJson },
    );
  } catch {
    return { ok: false, code: "UPDATE_ADOPTION_NETWORK_FAILURE" };
  }
  if (!found.ok)
    return {
      ok: false,
      // The installed release's own manifest being of a format this client
      // cannot read is a statement that it does not match what this client
      // understands: the existing mismatch refusal, never a success.
      code:
        found.code === "release_format_newer"
          ? "UPDATE_ADOPTION_RELEASE_MISMATCH"
          : `UPDATE_ADOPTION_${found.code.toUpperCase()}`,
      ...(found.retryAt === undefined ? {} : { retryAt: found.retryAt }),
    };
  if (!manifestDescribesRunningBuild(found.value, input.build))
    return { ok: false, code: "UPDATE_ADOPTION_RELEASE_MISMATCH" };
  return { ok: true, value: found.value };
}

export function adoptedRecordFor(input: {
  slot: string;
  userData: string;
  manifest: ReleaseManifest;
}): z.infer<typeof AdoptedBaseline> {
  return {
    schema: "farol.adopted-baseline/1",
    slot: input.slot,
    userData: input.userData,
    manifest: input.manifest,
    adoptedAt: new Date().toISOString(),
  };
}

// The native installer durably closes placement before the shell launches the
// app. Its verified manifest can anchor that first startup when GitHub is
// unavailable; the ordinary captured baseline is still published afterwards.
export const INSTALLER_RECORD_BYTES = 4096;

const InstallerRecord = z.strictObject({
  schema: z.literal("farol.bootstrap-install/2"),
  id: z.string().regex(/^[0-9a-f]{32}$/u),
  phase: z.enum(["pending", "completed", "refused"]),
  version: z.string().max(128),
  buildId: z.string().regex(/^[0-9a-f]{64}$/u),
  digest: z.string().regex(/^[0-9a-f]{64}$/u),
  installed: z.literal(SHARED_SLOT),
  profile: z.string().max(4096),
  manifest: z.unknown(),
});

export function installerManifestForAdoption(
  raw: unknown | null,
  profile: string,
  build: BuildIdentity,
): ReleaseManifest | null {
  if (raw === null) return null;
  if (
    typeof raw === "object" &&
    raw !== null &&
    ("schema" in raw || "Schema" in raw) &&
    ("schema" in raw ? raw.schema : raw.Schema) === "farol.bootstrap-install/1"
  ) {
    const phase =
      "phase" in raw ? raw.phase : "Phase" in raw ? raw.Phase : null;
    if (phase === "completed" || phase === "refused") return null;
    throw new Error("UPDATE_INSTALLER_CUSTODY_UNCONFIRMED");
  }
  const parsed = InstallerRecord.safeParse(raw);
  if (!parsed.success || parsed.data.profile !== profile)
    throw new Error("UPDATE_INSTALLER_CUSTODY_UNCONFIRMED");
  const record = parsed.data;
  if (record.phase === "pending")
    throw new Error("UPDATE_INSTALLER_CUSTODY_UNCONFIRMED");
  const manifest = recordedManifest(record);
  if (!manifest) throw new Error("UPDATE_INSTALLER_CUSTODY_UNCONFIRMED");
  // Native writes refused only after proving the namespace effect did not
  // occur. It cannot anchor adoption, but it cannot veto another accepted app.
  if (record.phase === "refused") return null;
  if (record.buildId !== build.buildId) return null;
  if (!manifestDescribesRunningBuild(manifest, build))
    throw new Error("UPDATE_INSTALLER_CUSTODY_UNCONFIRMED");
  return manifest;
}

/** The record's own manifest, when it says what the record says. */
function recordedManifest(
  record: z.infer<typeof InstallerRecord>,
): ReleaseManifest | null {
  const manifest = parseGithubReleaseManifest(record.manifest);
  return manifest.ok &&
    manifest.value.version === record.version &&
    manifest.value.buildId === record.buildId &&
    manifest.value.artifactSha256 === record.digest
    ? manifest.value
    : null;
}

// The installer holds this lock for as long as it works, and the kernel drops
// it when the installer ends in any way. Holding it proves no installer runs.
export async function holdInstallerCustody(
  custody: string,
): Promise<(() => Promise<void>) | null> {
  try {
    const lock = await openLock(
      path.join(custody, "lock"),
      constants.O_RDWR,
      "exclusive",
    );
    return () => lock.close();
  } catch {
    return null;
  }
}

/**
 * An installer stopped between placing the app and recording that it had (a
 * kill, a power loss, a failed last write) leaves its record pending, which
 * refuses every startup. With no installer running and the slot holding exactly
 * the recorded tree of the running build, the placement certainly happened, and
 * the record is completed as the installer would have. Anything less leaves it
 * pending. Returns the record as it then stands.
 */
export async function completeInstallerPlacement(
  input: Readonly<{
    record: unknown;
    profile: string;
    build: BuildIdentity;
    read: () => Promise<unknown>;
    hold: () => Promise<(() => Promise<void>) | null>;
    installedDigest: () => Promise<string>;
    write: (record: unknown) => Promise<void>;
  }>,
): Promise<unknown> {
  const unfinished = (raw: unknown) => {
    const parsed = InstallerRecord.safeParse(raw);
    if (!parsed.success) return null;
    const record = parsed.data;
    const manifest = recordedManifest(record);
    return record.phase === "pending" &&
      record.profile === input.profile &&
      record.buildId === input.build.buildId &&
      manifest &&
      manifestDescribesRunningBuild(manifest, input.build)
      ? record
      : null;
  };
  if (!unfinished(input.record)) return input.record;
  const release = await input.hold();
  if (!release) return input.record;
  try {
    // Read again: the installer may have written before it let go.
    const record = unfinished(await input.read());
    if (record && (await input.installedDigest()) === record.digest) {
      const completed = { ...record, phase: "completed" };
      // Both readers stop at this size, and "completed" is the longer word: a
      // record past it would refuse every later start and installation.
      const bytes = Buffer.byteLength(`${JSON.stringify(completed)}\n`);
      if (bytes <= INSTALLER_RECORD_BYTES) await input.write(completed);
    }
    return await input.read();
  } finally {
    await release();
  }
}

/**
 * Publish the record with one atomic rename. When it replaces a superseded
 * record, only that exact unchanged record is replaced: a changed or vanished
 * file belongs to another writer and is left for the caller to validate.
 * Returns whether this call published.
 */
export async function publishAdoptedRecord(input: {
  file: string;
  record: z.infer<typeof AdoptedBaseline>;
  replacing: string | null;
  read: RecordReader;
  write: (file: string, value: unknown) => Promise<void>;
}): Promise<boolean> {
  if (input.replacing !== null) {
    let current: string | undefined;
    const existing = await input.read(input.file, true, (value) => {
      current = value;
    });
    if (existing === null || current !== input.replacing) return false;
  }
  // A concurrent writer can only publish an equally validated record for this
  // running build and slot, so the last writer wins safely.
  await input.write(input.file, input.record);
  return true;
}
