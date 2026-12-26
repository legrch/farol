// The installed updater as its host sees it: what it asks the desktop to do and
// what it shows. A contract imports no module source and an application file no
// contract, so these shapes are written again beside app/installed, which holds
// its own until it is deleted; updater.test.ts fails typecheck when they differ.
// Only the search and the download differ: the class takes them already decided.

// A tick observes readiness; only discovery uses the longer network interval.
export const UPDATE_IDLE_CHECK_MS = 60_000;
export type ConfirmedUpdateRestart = Readonly<{
  kind: "interrupt-browser";
  version: string;
}>;

type UnsignedUpdateManifest = Readonly<{
  schema: "farol.github-release/1";
  // Historical manifests are local recovery evidence, never a second feed.
  repository: "legrch/farol" | "legrch/farol-releases";
  channel: "stable" | "owner-beta";
  product: "Farol";
  bundleId: "io.github.legrch.farol";
  version: string;
  buildVersion: string;
  sourceCommit: string;
  sourceTreeDigest: string;
  buildId: string;
  artifactSha256: string;
  archiveSha256: string;
  archiveName: string;
  archiveSize: number;
  platform: "darwin";
  arch: "arm64";
  signing: "unsigned";
  notarized: false;
  sourceDirty: false;
}>;
export type RetainedUpdateManifest =
  | UnsignedUpdateManifest
  | (Omit<
      UnsignedUpdateManifest,
      "schema" | "repository" | "signing" | "notarized"
    > &
      Readonly<{
        schema: "farol.github-release/2";
        repository: "legrch/farol";
        signing: "developer-id";
        teamId: string;
        notarized: true;
      }>);

export type ReadyUpdate = Readonly<{
  handle: string;
  manifest: RetainedUpdateManifest;
  notes?: string;
}>;

export type UpdateNotice = Readonly<{
  key: string;
  seen: boolean;
  blockedBy: string | null;
}>;

// Observational only: transferred bytes never establish a verified package.
export type UpdateDownloadProgress =
  | Readonly<{
      stage: "transferring";
      receivedBytes: number;
      totalBytes: number;
    }>
  | Readonly<{ stage: "verifying" }>;

// This is a persisted choice, not proof that any automatic release effect ran.
export type AutomaticUpdatePreference =
  | Readonly<{
      status: "confirmed";
      enabled: boolean;
      scope?: "download-and-install" | undefined;
    }>
  | Readonly<{ status: "blocked" | "unknown"; enabled: false; code: string }>;

export type AutomaticUpdatePreferenceResult =
  | Readonly<{
      status: "confirmed";
      enabled: boolean;
      scope?: "download-and-install" | undefined;
    }>
  | Readonly<{ status: "refused" | "unknown"; code: string }>;

// This independent choice never inherits the legacy download-only preference.
export type InstallOnQuitPreference =
  | Readonly<{
      status: "confirmed";
      scope: "install-on-normal-quit";
      enabled: boolean;
    }>
  | Readonly<{ status: "blocked" | "unknown"; enabled: false; code: string }>;

export type InstallOnQuitPreferenceResult =
  | Extract<InstallOnQuitPreference, { status: "confirmed" }>
  | Readonly<{ status: "refused" | "unknown"; code: string }>;

export type NormalQuitApplyContext = Readonly<{
  kind: "ordinary-quit";
  // Absolute deadline in the same clock as the existing Quit drain and now().
  deadlineAt: number;
  relaunch: false;
  requestQuit: false;
}>;

type UpdatePhaseView =
  | Readonly<{ phase: "unavailable"; code: string }>
  | Readonly<{ phase: "idle"; checkedAt: number | null }>
  | Readonly<{ phase: "checking" }>
  | Readonly<{ phase: "downloading"; progress?: UpdateDownloadProgress }>
  | Readonly<{
      phase: "available";
      offer?: string;
      version: string;
      deferred: boolean;
      notes?: string;
      notice?: UpdateNotice;
    }>
  | Readonly<{
      phase: "ready";
      offer?: string;
      version: string;
      deferred: boolean;
      blockedBy: string | null;
      notes?: string;
      notice?: UpdateNotice;
      // The timer installs it with no further choice, in this run.
      installsByItself?: boolean;
    }>
  | Readonly<{ phase: "applying"; version: string }>
  | Readonly<{
      phase: "failed";
      code: string;
      recoveryRequired: boolean;
      notice?: UpdateNotice;
      // When GitHub's limit ends; nothing is asked of it before then.
      retryAt?: number;
    }>;

export type UpdateView = UpdatePhaseView &
  Readonly<{
    automaticUpdatePreference?: AutomaticUpdatePreference;
    installOnQuitPreference?: InstallOnQuitPreference;
  }>;

type KnownFailure = Readonly<{
  ok: false;
  code: string;
  recoveryRequired?: boolean;
  retryAt?: number;
}>;
export type UpdateHandoff =
  | Readonly<{ status: "accepted" }>
  | Readonly<{ status: "blocked"; code: string }>
  | Readonly<{ status: "unknown"; code: string }>;
// What a search found, with the facts from which Go decides whether the owner
// sees it and whether it may be downloaded by itself.
export type UpdateFindings = Readonly<{
  ok: true;
  release: Readonly<{
    version: string;
    buildId: string;
    notes?: string | undefined;
  }> | null;
  // The build whose installation ended without success, seen at this start.
  declinedBuildId: string | null;
  // The Skip and Later record as it is kept. Null is one that cannot be read.
  choices: Readonly<{
    skippedVersion: string | null;
    deferredVersion: string | null;
  }> | null;
}>;
export type InstalledUpdaterPorts = Readonly<{
  now(): number;
  // Optional for transitional callers. Production uses the installed release owner.
  readAutomaticUpdatePreference?(): Promise<AutomaticUpdatePreference>;
  writeAutomaticUpdatePreference?(
    enabled: boolean,
    scope?: "download-and-install",
  ): Promise<AutomaticUpdatePreferenceResult>;
  // Missing ports mean OFF/unsupported. The host must load a separately scoped
  // durable choice; the existing auto-download record cannot supply this ACK.
  readInstallOnQuitPreference?(): Promise<unknown>;
  writeInstallOnQuitPreference?(
    enabled: boolean,
  ): Promise<InstallOnQuitPreferenceResult>;

  // Optional only for transitional callers without a notice projection. The
  // installed runtime supplies these ports through its existing preferences owner.
  notice?(
    view: UpdateView,
    version: string | null,
    reusePreviousFailure: boolean,
  ): Promise<UpdateNotice>;
  noticeSeen?(key: string): Promise<Readonly<{ ok: true }> | KnownFailure>;
  noticeFailureResolved?(): Promise<Readonly<{ ok: true }> | KnownFailure>;
  // Stop only this updater lifetime's network requests; filesystem cleanup still drains.
  cancelPending(): void;
  // Recovery must reverify the retained archive/package and reconcile any helper receipt.
  recover(): Promise<
    | Readonly<{
        ok: true;
        update: ReadyUpdate | null;
        /** Why it is still here though a restart was asked for. */
        blockedBy?: string;
      }>
    | KnownFailure
  >;
  discover(): Promise<UpdateFindings | KnownFailure>;
  // Downloads the build a search found, and no other.
  download(
    buildId: string,
    onProgress?: (progress: UpdateDownloadProgress) => void,
  ): Promise<Readonly<{ ok: true; update: ReadyUpdate }> | KnownFailure>;
  skip(buildId: string): Promise<Readonly<{ ok: true }> | KnownFailure>;
  defer(buildId: string): Promise<Readonly<{ ok: true }> | KnownFailure>;
  // A supervised transition may select one local archive in composition. This
  // port must stage and verify it through the same archive/package owner. It is
  // not a caller-supplied ReadyUpdate or an alternate persistence mechanism.
  prepareLocal?(): Promise<
    Readonly<{ ok: true; update: ReadyUpdate }> | KnownFailure
  >;
  retain(update: ReadyUpdate): Promise<void | KnownFailure>;
  // The composition holds existing admission fences, checks real obligations,
  // and hands off to the helper before it requests the application's normal quit.
  restart(
    update: ReadyUpdate,
    confirmation?: ConfirmedUpdateRestart,
  ): Promise<UpdateHandoff>;
  // Adapter into the SAME restart/apply engine, called before destructive Quit
  // drain. Acquire its original admission before stopping clients, use this
  // absolute deadline through preparation/rechecks/helper readiness, and refuse
  // late dispatch. Do not call quit(), relaunch, force work to stop, drop an
  // unknown admission/lock/journal, or substitute a helper. Accepted requires
  // the exact live helper's readiness ACK. The host's original Quit continues.
  // A private launch entry needs a successor relaunch to stay usable.
  canInstallOnNormalQuit?(): boolean;
  applyOnQuit?(
    update: ReadyUpdate,
    context: NormalQuitApplyContext,
  ): Promise<UpdateHandoff>;
  publish(view: UpdateView): void;
}>;
