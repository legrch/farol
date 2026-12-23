import { AsyncLocalStorage } from "node:async_hooks";
import { ownerComputerConsentDigest } from "../../../src/modules/computer/infra/repo/consent";
import { randomUUID } from "node:crypto";
import os from "node:os";
import { z } from "zod";
import {
  defaultSettings,
  invalidateStaleAgentVerification,
  invalidateStaleCodexTaskSource,
  invalidateStaleConnectorRuntime,
  advanceMarkedGeneration,
  carriedConnectorRuntime,
  invalidateUnboundComputerVerification,
  settingsError,
} from "../../../src/apps/desktop/settings/rules";
import {
  CodexAgentVerificationFieldsSchema,
  ProductConfigurationSnapshotSchema,
  ProductGeneralSettingsSchema,
  ProductSettingsSchema,
  SecureMcpAppSelectionSchema,
  SetupStepIdSchema,
  WorkspaceGitMetadataSchema,
  WorkspaceRootIdentitySchema,
  WorkspaceAccessCheckIdSchema,
  CodexTaskSelectionSchema,
  type ProductConfigurationSnapshot,
  type ProductSettings,
  type WorkspaceGitMetadata,
  type WorkspaceRootIdentity,
} from "../../../src/pkg/product-settings/contract";
import { connectorRuntimeUncertain } from "../../../src/pkg/product-settings/uncertainty";
import { ownerSettingsComputerApproval } from "../../../src/modules/computer/infra/repo/settings";
import type { TaskSettingsComparator } from "../bridge/current";
import type { SettingsStoreScope } from "./document";

import type {
  TaskModelPolicyResolution,
  TaskModelPolicyResolver,
} from "../bridge/policy";
import type { TaskSelectionRequest } from "../../../src/pkg/owner-config/contract";

import {
  workspaceInputSchema,
  verificationInputSchema,
  chatGptObservationSchema,
  codexHostInputSchema,
  codexHostFailureSchema,
  codexHostLiveInputSchema,
  codexHostLiveFailureSchema,
  codexAgentFailureSchema,
  secureMcpTunnelClientInputSchema,
  secureMcpTunnelInputSchema,
  secureMcpRuntimeInputSchema,
  secureMcpAttachmentInputSchema,
  secureMcpChallengeInputSchema,
  type MutationResult,
  WORKSPACE_DRIFT_NEEDS_ACTION,
  workspaceCheckEvidence,
  type ProductSettingsStoreOptions,
  type ConditionalSettingsWrite,
  type OriginalStopSettingsPlan,
  type OriginalStopSettingsAck,
  type OriginalStopSettingsResult,
  type SettingsDeliveryStore,
  type WorkspaceEditLeaseHold,
  type WorkspaceEditLeaseGuard,
  type ComputerSettingsPublication,
  type ProductConfigurationDependencies,
} from "./input";
import {
  WorkspaceEditLeaseLost,
  createSettingsDelivery,
  type SettingsDelivery,
} from "./delivery";
import { ProductSettingsStore, type StoreWriteFence } from "./store";
import {
  originalStopAdmissible,
  originalStopCandidate,
  originalStopPlan,
  originalStopReadbackMatches,
  originalStopReceipt,
  originalStopSelectionRefusal,
  type OriginalStopSelection,
} from "./stop";
import {
  legacyAppPendingSeparable,
  legacyVerificationWithdrawalPending,
  taskSourceWithdrawalFloor,
  withLastVerifiedAttachmentKept,
  withLegacyAppPendingSeparated,
  withLegacyVerificationWithdrawn,
} from "./legacy";
import {
  codexAgentVerificationAdmitted,
  codexHostMatchesLiveInput,
  withChatGptObservation,
  withCodexAgentFailure,
  withCodexAgentVerification,
  withCodexHost,
  withCodexHostFailure,
  withCodexHostLiveFailure,
  withCodexHostLiveVerification,
  withCodexTaskRoute,
  withoutCodexHost,
  withoutCodexTaskRoute,
} from "./native";
import {
  settingsCommand,
  settingsFacts,
  withPatch,
  type SettingsChange,
  type SettingsRules,
} from "./policy";

export {
  ProductSettingsStore,
  WORKSPACE_DRIFT_NEEDS_ACTION,
  workspaceCheckEvidence,
};
export type {
  ProductSettingsStoreOptions,
  ConditionalSettingsWrite,
  OriginalStopSettingsPlan,
  OriginalStopSettingsAck,
  OriginalStopSettingsResult,
  SettingsDeliveryStore,
  WorkspaceEditLeaseHold,
  WorkspaceEditLeaseGuard,
  ComputerSettingsPublication,
  ProductConfigurationDependencies,
};

type Refused = Extract<MutationResult, { ok: false }>["error"];

const RULED: readonly Refused[] = [
  "SETTINGS_INPUT_INVALID",
  "WORKSPACE_SELECTION_PROTECTED",
  "WORKSPACE_NOT_FOUND",
  "WORKSPACE_ROOT_CHANGED",
  "AUTHORITY_CHANGE_IN_PROGRESS",
  "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
  "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
  "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
];

// A code outside the rules' own set means Go could not read the request: no
// rule ruled, as when there is no answer at all.
const ruledRefusal = (code: string): Refused =>
  RULED.find((known) => known === code) ?? "SETTINGS_UNAVAILABLE";

// A completion fence refuses before Settings publication.
class SetupIncomplete extends Error {}

// The durable document is not the one a credential settlement was admitted
// against. It carries the document the check already read, so the service can
// adopt it even when the reload that follows fails.
class SettingsDurableSourceChanged extends Error {
  constructor(readonly durable: ProductSettings | null) {
    super("settings source changed");
  }
}

// A settlement result that also says the durable document had moved on, so the
// credential owner can drop recovery it can no longer prove it owns.
export type CredentialSettlementResult = MutationResult &
  Readonly<{ durableSourceChanged?: true }>;

// What the owner approves in these settings, apart from when it is read.
const standingApproval = (settings: ProductSettings) =>
  ownerSettingsComputerApproval(settings, 0);

export class ProductConfigurationService {
  private readonly now: () => string;
  private readonly id: () => string;
  private readonly homeDirectory: string;
  private current: ProductSettings | null = null;
  private currentError: ProductConfigurationSnapshot | null = null;
  private taskSourceWithdrawalGeneration: number | null = null;
  // One owner change at a time: each runs, with the checks its caller makes
  // against the current settings, through to its commit before the next one
  // clones them. Re-entrant, so a method that checks and then mutates holds
  // one turn, not two.
  private readonly turn = new AsyncLocalStorage<true>();
  private tail: Promise<unknown> = Promise.resolve();
  private readonly promotionLease: WorkspaceEditLeaseGuard | undefined;
  private readonly delivery: SettingsDelivery;
  private readonly taskModelPolicy: TaskModelPolicyResolver | undefined;
  private readonly taskSettingsCompare: TaskSettingsComparator | undefined;
  private readonly settingsRules: SettingsRules | undefined;
  private withdrawComputerAuthority: ProductConfigurationDependencies["withdrawComputerAuthority"];
  // The typed settings writer retains each admission lease through the native
  // edit outcome. The host finally wrapper releases it; conditional pending
  // clearance is a backstop. A restart drops only this in-memory reference;
  // update/lease.ts owns recovery of the original on-disk holder.
  private readonly pendingEditLeases = new Map<
    string,
    WorkspaceEditLeaseHold
  >();

  constructor(
    private readonly store: ProductSettingsStore,
    dependencies: ProductConfigurationDependencies = {},
  ) {
    this.now = dependencies.now ?? (() => new Date().toISOString());
    this.id = dependencies.id ?? randomUUID;
    this.homeDirectory = dependencies.homeDirectory ?? os.homedir();
    this.promotionLease = dependencies.promotionLease;
    this.taskModelPolicy = dependencies.taskModelPolicy;
    this.taskSettingsCompare = dependencies.taskSettingsCompare;
    this.settingsRules = dependencies.settingsRules;
    this.withdrawComputerAuthority = dependencies.withdrawComputerAuthority;
    // Every port reads the service late: the settings, the queue and the
    // withdrawal hook (attached after construction) are never captured.
    this.delivery = createSettingsDelivery({
      store,
      settings: {
        current: () => this.current,
        settle: (settings) => {
          this.current = settings;
          this.currentError = null;
        },
        lose: () => {
          this.current = null;
          this.currentError = settingsError(
            new Error("SETTINGS_WRITE_OUTCOME_UNKNOWN"),
          );
        },
      },
      exclusive: (work) => this.exclusive(work),
      authority: {
        approval: standingApproval,
        withdrawal: () => this.withdrawComputerAuthority?.bind(this),
        changed: (before, candidate, original) =>
          this.computerAuthorityChanged(before, candidate, original),
      },
      leases: {
        guard: this.promotionLease,
        keep: (operationId, lease) =>
          this.pendingEditLeases.set(operationId, lease),
        release: (operationId) => this.releaseWorkspaceEditLease(operationId),
      },
    });
  }

  // Trusted boot composition only, after initial settings readback and before
  // IPC admission. Existing configured callbacks can never be replaced.
  attachComputerAuthority(
    withdraw: NonNullable<
      ProductConfigurationDependencies["withdrawComputerAuthority"]
    >,
  ): void {
    if (this.withdrawComputerAuthority || typeof withdraw !== "function")
      throw new Error("COMPUTER_AUTHORITY_ALREADY_BOUND");
    this.withdrawComputerAuthority = withdraw;
  }

  // Exactly one trusted host binding, using the existing document and writer.
  // This is not a renderer API and does not activate the Go delivery service.
  attachSettingsDeliveryStore(
    scope: SettingsStoreScope,
  ): SettingsDeliveryStore {
    return this.delivery.attach(scope);
  }

  async initialize(): Promise<void> {
    if (this.delivery.fenced) return;
    try {
      let loaded = await this.store.load();
      if (loaded === null) {
        await this.store.save(defaultSettings(this.id));
        loaded = await this.store.load();
      }
      if (loaded === null) throw new Error("SETTINGS_READ_BACK_FAILED");
      if (this.delivery.fenced) return;
      this.current = this.fenceTaskSource(loaded);
      this.currentError = null;
    } catch (error) {
      this.current = null;
      this.currentError = settingsError(error);
      return;
    }
    // Older builds used the same flag for an external Send and a credential
    // write; only the exact pending-app record can be separated.
    if (legacyAppPendingSeparable(this.current)) {
      const migrated = await this.mutate(withLegacyAppPendingSeparated);
      if (!migrated.ok) return;
    }
    // Settings saved before folder identities existed may still name a
    // verified workspace without one; withdraw that verification before any
    // consumer reads it, and persist the withdrawal like any other change.
    if (legacyVerificationWithdrawalPending(this.current)) {
      const withdrawn = await this.mutate((settings) => ({
        ...settings,
        revision: settings.revision + 1,
      }));
      if (!withdrawn.ok) {
        const invalidated = withLegacyVerificationWithdrawn(this.current);
        this.taskSourceWithdrawalGeneration = taskSourceWithdrawalFloor(
          this.current,
          invalidated,
          this.taskSourceWithdrawalGeneration,
        );
        this.current = this.fenceTaskSource(invalidated);
      }
    }
  }

  // An older profile holds only its live proof. Go keeps it as the last
  // verified one, once the core is attached and before anything can clear the
  // live field. A refusal or no answer leaves the file for the next start, and
  // nothing reads as verified because of it.
  async captureLiveAttachment(): Promise<MutationResult> {
    return this.ruled(() => ({ kind: "capture", input: {} }), {
      skipUnchanged: true,
    });
  }

  snapshot(): ProductConfigurationSnapshot {
    const snapshot =
      this.current === null
        ? (this.currentError ?? {
            status: "error" as const,
            error: "SETTINGS_READ_FAILED" as const,
          })
        : {
            status: "ready" as const,
            settings: structuredClone(this.fenceTaskSource(this.current)),
          };
    return ProductConfigurationSnapshotSchema.parse(snapshot);
  }

  async updateGeneral(input: unknown): Promise<MutationResult> {
    const parsed = ProductGeneralSettingsSchema.safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.mutate((settings) => ({
      ...settings,
      revision: settings.revision + 1,
      general: parsed.data,
    }));
  }

  async recordSecureMcpTunnelClient(input: unknown): Promise<MutationResult> {
    const parsed = secureMcpTunnelClientInputSchema.safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.ruled(() => ({
      kind: "selectClient",
      now: this.now(),
      input: parsed.data,
    }));
  }

  async configureSecureMcpTunnel(input: unknown): Promise<MutationResult> {
    const parsed = secureMcpTunnelInputSchema.safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.ruled(() => ({ kind: "selectTunnel", input: parsed.data }));
  }

  // The credential file is a separate durable writer. Fence connector use
  // before its replacement begins, so a crash or failed post-rename sync
  // cannot leave an old Settings admission pointing at new secret bytes.
  async beginSecureMcpCredentialChange(): Promise<MutationResult> {
    // The key is replaced only behind a fence this answer really raised.
    return this.ruled(() => ({ kind: "beginCredential", input: {} }), {
      holds: (next, before) =>
        next.setup.connect.outcomeUnknown &&
        next.connectors.secureMcp.generation ===
          before.connectors.secureMcp.generation + 1,
    });
  }

  // Only the host that has completed the exact credential write may clear
  // this pending fence. An unrelated Settings mutation cannot settle it.
  async completeSecureMcpCredentialChange(
    input: unknown,
    expectedGeneration: number,
    expectedRevision?: number,
  ): Promise<CredentialSettlementResult> {
    const parsed = secureMcpTunnelInputSchema.safeParse(input);
    if (
      !parsed.success ||
      !Number.isSafeInteger(expectedGeneration) ||
      (expectedRevision !== undefined &&
        !Number.isSafeInteger(expectedRevision))
    )
      return this.failure("SETTINGS_INPUT_INVALID");
    return this.settle(() => ({
      kind: "completeCredential",
      input: {
        tunnelId: parsed.data.tunnelId,
        generation: expectedGeneration,
        revision: expectedRevision,
      },
    }));
  }

  // A credential settlement is conditional on the DURABLE document, not on the
  // cached one. A write whose readback and fallback both failed leaves the
  // cache behind the disk; checking only the cache would let a settlement
  // overwrite that newer revision. The comparison runs right before the bytes
  // become durable, so a mismatch leaves the file as it was, and the generic
  // failure path then adopts the document the disk actually holds.
  private durableDocumentFence(
    expected: ProductSettings,
    onChanged: () => void,
  ): StoreWriteFence {
    return {
      beforeWrite: async () => {
        const durable = await this.store.load();
        if (
          durable === null ||
          JSON.stringify(this.fenceTaskSource(durable)) !==
            JSON.stringify(expected)
        ) {
          onChanged();
          throw new SettingsDurableSourceChanged(durable);
        }
      },
    };
  }

  // Only the credential owner that knows the key was never replaced may call
  // this, and only for the exact fenced document it produced. It is a
  // conditional write, not a generic commit: any other revision refuses.
  async releaseSecureMcpCredentialChange(expected: {
    generation: number;
    revision: number;
  }): Promise<CredentialSettlementResult> {
    if (
      !Number.isSafeInteger(expected.generation) ||
      !Number.isSafeInteger(expected.revision)
    )
      return this.failure("SETTINGS_INPUT_INVALID");
    return this.settle(() => ({
      kind: "releaseCredential",
      input: {
        generation: expected.generation,
        revision: expected.revision,
      },
    }));
  }

  // A credential settlement is admitted against the cached document and
  // written only over that same durable one.
  private settle(
    change: () => SettingsChange,
  ): Promise<CredentialSettlementResult> {
    return this.exclusive(async () => {
      const current = this.current;
      if (!current) return this.failure("CONNECTOR_RUNTIME_OUTCOME_UNKNOWN");
      let changed = false;
      const result = await this.ruled(change, {
        fence: this.durableDocumentFence(current, () => (changed = true)),
        provenPending: true,
        adopt: true,
      });
      return changed ? { ...result, durableSourceChanged: true } : result;
    });
  }

  async selectSecureMcpChatGptApp(input: unknown): Promise<MutationResult> {
    const parsed = SecureMcpAppSelectionSchema.safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.ruled(() => ({ kind: "selectApp", input: parsed.data }));
  }

  async recordSecureMcpCredential(
    credential: unknown,
  ): Promise<MutationResult> {
    const parsed = z.enum(["missing", "stored"]).safeParse(credential);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.ruled(() => ({
      kind: "recordCredential",
      input: { credential: parsed.data },
    }));
  }

  async recordSecureMcpRuntime(input: unknown): Promise<MutationResult> {
    const parsed = secureMcpRuntimeInputSchema.safeParse(input);
    if (!parsed.success || this.current === null) {
      return this.failure("SETTINGS_INPUT_INVALID");
    }
    const result = await this.ruled(() => ({
      kind: "observeRuntime",
      now: this.now(),
      input: parsed.data,
    }));
    if (parsed.data.state === "outcome_unknown")
      // The record itself, so that a pending app check does not hide it.
      await this.keepUnknown(result, connectorRuntimeUncertain, (settings) => ({
        ...settings,
        connectors: {
          ...settings.connectors,
          secureMcp: {
            ...settings.connectors.secureMcp,
            runtime: {
              ...parsed.data,
              connectorGeneration: settings.connectors.secureMcp.generation,
              computerGeneration: settings.computer.generation,
              observedAt: this.now(),
            },
            // They prove a ready runtime, which this is not.
            challenge: null,
            attachment: null,
          },
        },
        setup: {
          ...settings.setup,
          connect: {
            ...settings.setup.connect,
            reachable: "unknown" as const,
            verified: null,
            outcomeUnknown: true,
          },
        },
      }));
    return result;
  }

  async recordSecureMcpChallenge(input: unknown): Promise<MutationResult> {
    const parsed = secureMcpChallengeInputSchema.safeParse(input);
    if (!parsed.success || this.current === null) {
      return this.failure("SETTINGS_INPUT_INVALID");
    }
    return this.ruled(() => ({
      kind: "prepareChallenge",
      now: this.now(),
      input: parsed.data,
    }));
  }

  async recordSecureMcpAttachment(input: unknown): Promise<MutationResult> {
    const parsed = secureMcpAttachmentInputSchema.safeParse(input);
    if (!parsed.success || this.current === null) {
      return this.failure("SETTINGS_INPUT_INVALID");
    }
    // Go admits only the exact challenge, runtime, Computer and workspace, so
    // this write proves what became of the pending app check.
    return this.ruled(
      () => ({ kind: "attach", now: this.now(), input: parsed.data }),
      { provenPending: true },
    );
  }

  // Sole-writer, one-shot stopped publication for the ORIGINAL durable C7
  // operation. The callback must confirm Go settings_intent before ANY save.
  // A lost intent reply or post-rename readback is never recovered by matching
  // bytes, the generic commit fallback, or another Settings save.
  async commitOriginalStoppedSettings(
    selection: OriginalStopSelection,
    admitIntent: (plan: OriginalStopSettingsPlan) => Promise<void>,
    current: () => boolean,
  ): Promise<OriginalStopSettingsResult> {
    return this.exclusive(async () => {
      const original = this.current;
      if (
        !originalStopAdmissible(
          original,
          this.delivery.fenced,
          admitIntent,
          current,
        ) ||
        !current() ||
        originalStopSelectionRefusal(
          original,
          selection,
          ownerComputerConsentDigest,
        ) !== null
      )
        return { status: "not_written" };
      // Go rules the stopped document. Without its ruling nothing is admitted.
      let patch: string;
      try {
        if (!this.settingsRules) return { status: "not_written" };
        const ruling = await this.settingsRules(
          original.revision,
          settingsFacts(original),
          settingsCommand({
            kind: "publishStop",
            now: this.now(),
            input: { purpose: "stop", revision: selection.expectedRevision },
          }),
        );
        if (ruling.status !== "answered") return { status: "not_written" };
        patch = ruling.patch;
      } catch {
        return { status: "not_written" };
      }
      const stop = originalStopCandidate(
        original,
        selection,
        ownerComputerConsentDigest,
        patch,
      );
      if (stop.kind !== "candidate") return { status: "not_written" };
      const candidate = stop.settings;
      const plan = originalStopPlan(original, candidate, selection);
      // Admission is a protected Go RPC. If its original response is lost, no
      // Settings write is dispatched. There is no new operation or retry.
      try {
        if (!current() || this.current !== original)
          return { status: "not_written" };
        await admitIntent(plan);
      } catch {
        return { status: "unknown" };
      }
      let result: ConditionalSettingsWrite;
      try {
        result = await this.store.saveConditional(original, candidate, {
          beforeWrite: async () => {
            if (!current() || this.current !== original || this.delivery.fenced)
              throw new Error("ORIGINAL_STOP_SETTINGS_CHANGED");
          },
          assertBeforePublication: () => {
            if (!current() || this.current !== original || this.delivery.fenced)
              throw new Error("ORIGINAL_STOP_SETTINGS_FENCED");
          },
        });
      } catch {
        this.delivery.latchLoss();
        return { status: "unknown" };
      }
      if (result.status === "unknown") {
        this.delivery.latchLoss();
        return { status: "unknown" };
      }
      if (result.status === "not_written") return result;
      if (
        !current() ||
        this.current !== original ||
        !originalStopReadbackMatches(
          result.settings,
          candidate,
          plan,
          selection,
          ownerComputerConsentDigest,
        )
      ) {
        this.delivery.latchLoss();
        return { status: "unknown" };
      }
      this.current = result.settings;
      this.currentError = null;
      return {
        status: "committed",
        settings: result.settings,
        receipt: originalStopReceipt(plan),
      };
    });
  }

  // A confirmed stop Farol made itself: the runtime stays saved, unreachable
  // and owed back.
  async recordSecureMcpDrained(): Promise<MutationResult> {
    return this.recordSecureMcpStopped(undefined, "update");
  }

  async recordSecureMcpStopped(
    resumeRefusal?:
      | "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE"
      | "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
    purpose: "stop" | "update" = "stop",
    expectedRevision?: number,
  ): Promise<MutationResult> {
    // A stopped publication must not absorb a command queued ahead of it: Go
    // checks the revision inside this writer's turn.
    return this.ruled(() => ({
      kind: "publishStop",
      now: this.now(),
      input: { refusal: resumeRefusal, purpose, revision: expectedRevision },
    }));
  }

  async addReadonlyWorkspace(input: unknown): Promise<MutationResult> {
    return this.addWorkspace(input, "read");
  }

  async addWorkspace(
    input: unknown,
    access: "read" | "write",
  ): Promise<MutationResult> {
    if (access !== "read" && access !== "write")
      return this.failure("SETTINGS_INPUT_INVALID");
    const parsed = workspaceInputSchema.safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.ruled(() => ({
      kind: "add",
      input: {
        id: this.id(),
        home: this.homeDirectory,
        root: parsed.data.root,
        label: parsed.data.label,
        access,
        rootIdentity: parsed.data.rootIdentity,
      },
    }));
  }

  async renameComputer(input: unknown): Promise<MutationResult> {
    const parsed = z.string().trim().min(1).max(80).safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.ruled(() => ({ kind: "rename", input: { name: parsed.data } }));
  }

  async removeWorkspace(workspaceId: string): Promise<MutationResult> {
    return this.ruled(() => ({ kind: "remove", input: { workspaceId } }));
  }

  async updateWorkspaceExclusions(
    workspaceId: string,
    input: unknown,
  ): Promise<MutationResult> {
    const parsed = z.array(z.string()).max(32).safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.ruled(() => ({
      kind: "exclude",
      input: { workspaceId, excludedPaths: parsed.data },
    }));
  }

  async updateWorkspaceAccess(
    workspaceId: string,
    access: "read" | "write",
  ): Promise<MutationResult> {
    return this.ruled(
      () => ({ kind: "access", input: { workspaceId, access } }),
      { skipUnchanged: true },
    );
  }

  async updateWorkspaceGitHistory(
    workspaceId: string,
    approved: boolean,
  ): Promise<MutationResult> {
    return this.ruled(
      () => ({ kind: "history", input: { workspaceId, approved } }),
      { skipUnchanged: true },
    );
  }

  async updateComputerCommands(input: unknown): Promise<MutationResult> {
    const parsed = z
      .enum(["none", "verification", "workspace"])
      .safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.ruled(
      () => ({ kind: "commands", input: { commands: parsed.data } }),
      { skipUnchanged: true },
    );
  }

  // A distinct owner choice through the same serialized settings publication.
  // Existing profiles, restrictions and in-flight receipts are never rewritten.
  async updateComputerFilePolicy(input: unknown): Promise<MutationResult> {
    const parsed = z.enum(["", "approved-roots-v1"]).safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.ruled(
      () => ({ kind: "policy", input: { filePolicy: parsed.data } }),
      { skipUnchanged: true },
    );
  }

  // Persist uncertainty before the app verification is dispatched. A lost
  // renderer reply or restart must not turn that attempt into a retry button.
  async recordSecureMcpAppPending(
    runtimeGeneration: string,
  ): Promise<MutationResult> {
    return this.ruled(() => ({
      kind: "recordPending",
      input: { runtimeGeneration },
    }));
  }

  // The route may positively report that no click occurred after dispatch
  // intent was recorded. Clear only that exact attempt's uncertainty; a lost
  // acknowledgement or any changed binding must remain outcome-unknown.
  async clearSecureMcpAppPendingBeforeSubmit(
    expected: Readonly<{
      tunnelId: string;
      connectorGeneration: number;
      computerGeneration: number;
      runtimeGeneration: string;
      challengeSha256: string;
      buildId: string;
      workspaceId: string | null;
    }>,
  ): Promise<MutationResult> {
    // Only the exact original binding and positive before-submit result
    // clears the pending app attempt; Go checks it against this revision.
    return this.ruled(
      () => ({
        kind: "clearPending",
        input: {
          tunnelId: expected.tunnelId,
          connectorGeneration: expected.connectorGeneration,
          computerGeneration: expected.computerGeneration,
          runtimeGeneration: expected.runtimeGeneration,
          challengeSha256: expected.challengeSha256,
          buildId: expected.buildId,
          workspaceId: expected.workspaceId,
        },
      }),
      { provenPending: true },
    );
  }

  // Refresh content-free evidence for an already bound folder. A changed
  // effective approval policy gets a new generation without selecting a root.
  async recordFolderAccessCheck(
    workspaceId: string,
    expectedGeneration: number,
    buildId: string,
    rootIdentity: WorkspaceRootIdentity,
    success: boolean,
    issuedCheckId?: string,
    writableByOthers?: true,
  ): Promise<MutationResult> {
    const checkId =
      WorkspaceAccessCheckIdSchema.optional().safeParse(issuedCheckId);
    if (
      !checkId.success ||
      !/^[a-f0-9]{64}$/u.test(buildId) ||
      !WorkspaceRootIdentitySchema.safeParse(rootIdentity).success
    )
      return this.failure("SETTINGS_INPUT_INVALID");
    return this.ruled(() => ({
      kind: "check",
      input: {
        workspaceId,
        expectedGeneration,
        buildId,
        checkId: checkId.data,
        rootIdentity,
        success,
        writableByOthers,
        at: this.now(),
      },
    }));
  }

  // Explicit owner Verify may bind a legacy unbound folder before the Go
  // inspection. Persisting this observation is not successful verification.
  // The exact normal withdraw/save/readback/publish sequence makes it available
  // to Go without a temporary approval that bypasses the settings owner.
  async bindWorkspaceRootIdentity(
    workspaceId: string,
    expectedRevision: number,
    expectedRoot: string,
    rootIdentity: WorkspaceRootIdentity,
  ): Promise<MutationResult> {
    const identity = WorkspaceRootIdentitySchema.safeParse(rootIdentity);
    if (!identity.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.ruled(() => ({
      kind: "bind",
      input: {
        workspaceId,
        expectedRevision,
        expectedRoot,
        rootIdentity: identity.data,
      },
    }));
  }

  // A saved folder's directory identity no longer matches its binding (for
  // example macOS renumbered the startup volume at boot, or the folder was
  // replaced). Its last check described the old binding, so withdraw it, and
  // withdraw the saved connector runtime that carried that grant: the sidebar
  // must not claim Connected and nothing may resume or restart with it. This
  // only reduces authority. It never rebinds and keeps the approval and ID.
  // The withdrawal is conditioned on exactly what the caller observed: the
  // folder's stored identity AND its check evidence (`observed`, from
  // workspaceCheckEvidence). An unrelated save cannot discard detected drift,
  // and a newer successful check cannot be erased by an older observation.
  async withdrawDriftedWorkspaceChecks(
    drifted: readonly Readonly<{
      workspaceId: string;
      root: string;
      rootIdentity: WorkspaceRootIdentity;
      observed: string;
    }>[],
    // The caller's admission (Quit) fence, checked again right before the
    // write and its publication, after this call may have waited its turn.
    admissionOpen: () => boolean = () => true,
  ): Promise<MutationResult> {
    if (drifted.length === 0) return this.failure("SETTINGS_INPUT_INVALID");
    let observed: object[];
    try {
      observed = drifted.map((item) => ({
        workspaceId: item.workspaceId,
        root: item.root,
        rootIdentity: item.rootIdentity,
        evidence: JSON.parse(item.observed) as unknown,
      }));
    } catch {
      return this.failure("WORKSPACE_ROOT_CHANGED");
    }
    const quitFence = () => {
      if (!admissionOpen()) throw new Error("AUTHORITY_CHANGE_IN_PROGRESS");
    };
    return this.ruled(() => ({ kind: "drift", input: { drifted: observed } }), {
      skipUnchanged: true,
      admit: admissionOpen,
      fence: {
        beforeWrite: async () => quitFence(),
        assertBeforePublication: quitFence,
      },
    });
  }

  // Owner verification is when a workspace's folder is bound: a workspace
  // approved before identities were recorded is bound to the folder this
  // verification observed, and a bound workspace is never rebound to another
  // object. It also approves exactly the linked Git metadata it observed, or
  // clears a grant when the metadata now lives inside the root (null).
  async recordComputerVerification(
    workspaceId: string,
    input: unknown,
    observed: Readonly<{
      rootIdentity: WorkspaceRootIdentity;
      checkId?: string;
      gitMetadata?: WorkspaceGitMetadata | null;
      writableByOthers?: true;
      expectedGeneration?: number;
      expectedRoot?: string;
      expectedRevision?: number | undefined;
    }>,
  ): Promise<MutationResult> {
    const parsed = verificationInputSchema.safeParse(input);
    const checkId = WorkspaceAccessCheckIdSchema.optional().safeParse(
      observed.checkId,
    );
    const identity = WorkspaceRootIdentitySchema.safeParse(
      observed.rootIdentity,
    );
    const gitMetadata = WorkspaceGitMetadataSchema.nullable()
      .optional()
      .safeParse(observed.gitMetadata);
    if (
      !parsed.success ||
      !identity.success ||
      !gitMetadata.success ||
      !checkId.success
    ) {
      return this.failure("SETTINGS_INPUT_INVALID");
    }
    // In one turn of the writer: no other write lands between the comparison
    // and the ruled record.
    return this.exclusive(async () => {
      if (
        observed.expectedRevision !== undefined &&
        this.current?.revision !== observed.expectedRevision
      )
        return this.failure("AUTHORITY_CHANGE_IN_PROGRESS");
      return this.ruled(() => ({
        kind: "verify",
        input: {
          workspaceId,
          ...parsed.data,
          checkId: checkId.data,
          checkedAt: this.now(),
          verifiedAt: this.now(),
          rootIdentity: identity.data,
          writableByOthers: observed.writableByOthers,
          expectedGeneration: observed.expectedGeneration,
          expectedRoot: observed.expectedRoot,
          gitMetadata: gitMetadata.data,
        },
      }));
    });
  }

  // Compatibility ACK for historical TS pending records. Go-owned pending
  // delivery is cleared only through its exact receipt and typed storage port.
  clearPendingWorkspaceEdit(operationId: string): Promise<MutationResult> {
    return this.exclusive(() => this.clearPendingEdit(operationId));
  }

  recordComputerMutationOutcomeUnknown(
    workspaceId: string,
  ): Promise<MutationResult> {
    return this.exclusive(() => this.recordMutationOutcomeUnknown(workspaceId));
  }

  // The host's withSettingsEditLease finally releases the typed writer's hold
  // after the effect outcome. Repeated release, or no original hold, is a no-op.
  async releaseWorkspaceEditLease(operationId: string): Promise<void> {
    const lease = this.pendingEditLeases.get(operationId);
    if (!lease) return;
    this.pendingEditLeases.delete(operationId);
    await lease.release();
  }

  private async clearPendingEdit(operationId: string): Promise<MutationResult> {
    if (this.current === null) return this.failure("SETTINGS_UNAVAILABLE");
    const pending = this.current.computer.pendingEdit;
    if (pending?.operationId !== operationId || "backend" in pending) {
      return this.failure("WORKSPACE_MUTATION_NOT_PENDING");
    }
    const result = await this.mutate((settings) => ({
      ...settings,
      revision: settings.revision + 1,
      computer: { ...settings.computer, pendingEdit: null },
    }));
    // Compatibility backstop; normal Go clearing uses the typed storage port.
    // An absent or already released hold remains a no-op.
    await this.releaseWorkspaceEditLease(operationId);
    return result;
  }

  private async recordMutationOutcomeUnknown(
    workspaceId: string,
  ): Promise<MutationResult> {
    const result = await this.ruled(() => ({
      kind: "uncertain",
      input: { workspaceId },
    }));
    await this.keepUnknown(
      result,
      (settings) => settings.setup.computer.outcomeUnknown,
      (settings) =>
        advanceMarkedGeneration(
          settings,
          {
            ...settings,
            setup: {
              ...settings.setup,
              computer: { ...settings.setup.computer, outcomeUnknown: true },
            },
          },
          standingApproval,
        ),
    );
    return result;
  }

  // When the rules alone cannot be asked, the unknown record is still written;
  // it grants nothing. It cannot help when the core itself is lost: the
  // authority comparison and the delivery fence of the write need it.
  private async keepUnknown(
    recorded: MutationResult,
    marked: (settings: ProductSettings) => boolean,
    mark: (settings: ProductSettings) => ProductSettings,
  ): Promise<void> {
    if (recorded.ok || recorded.error !== "SETTINGS_UNAVAILABLE") return;
    await this.exclusive(async () => {
      const current = this.current;
      if (!current || marked(current))
        return this.failure("SETTINGS_UNAVAILABLE");
      return this.commit((settings) => ({
        ...mark(settings),
        revision: settings.revision + 1,
      }));
    });
  }

  async recordChatGptObservation(
    input: unknown,
    preserveOutcomeUnknown = false,
  ): Promise<MutationResult> {
    const parsed = chatGptObservationSchema.safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.mutate((settings) =>
      withChatGptObservation(
        settings,
        parsed.data,
        () => this.now(),
        preserveOutcomeUnknown,
      ),
    );
  }

  async recordCodexHost(input: unknown): Promise<MutationResult> {
    const parsed = codexHostInputSchema.safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.mutateCodexHost((settings) =>
      withCodexHost(settings, parsed.data, () => this.now()),
    );
  }

  // Keep the existing settings writer's turn across this pure Go decision.
  // No adapter recomputes policy when Go is absent or a reply is lost/stale.
  resolveTaskModel(
    request: TaskSelectionRequest,
  ): Promise<TaskModelPolicyResolution> {
    const captured = structuredClone(request);
    return this.exclusive(async () => {
      const current = this.current;
      if (!current || !this.taskModelPolicy || this.delivery.fenced)
        return { status: "unavailable" };
      try {
        const result = await this.taskModelPolicy(
          current.revision,
          structuredClone(current.tasks ?? null),
          captured,
        );
        if (this.current !== current || this.delivery.fenced)
          return { status: "unavailable" };
        return result;
      } catch {
        return { status: "unavailable" };
      }
    });
  }

  async recordCodexTaskRoute(
    input: unknown,
    expectedRevision?: number,
  ): Promise<MutationResult> {
    const parsed = CodexTaskSelectionSchema.safeParse(input);
    if (!parsed.success) {
      return this.failure("SETTINGS_INPUT_INVALID");
    }
    const selected = parsed.data;
    const revision = expectedRevision ?? this.current?.revision;
    return this.exclusive(async () => {
      if (!this.current) return this.failure("SETTINGS_UNAVAILABLE");
      if (this.current.revision !== revision)
        return this.failure("SETTINGS_INPUT_INVALID");
      const model = await this.resolveTaskModel({
        harness: selected.harness,
      });
      if (model.status !== "ready")
        return this.failure("SETTINGS_INPUT_INVALID");
      return this.mutate((current) =>
        withCodexTaskRoute(current, selected, revision, () => this.now()),
      );
    });
  }

  async clearCodexTaskRoute(): Promise<MutationResult> {
    return this.mutate(withoutCodexTaskRoute);
  }

  async recordCodexHostLiveVerification(
    input: unknown,
  ): Promise<MutationResult> {
    const parsed = codexHostLiveInputSchema.safeParse(input);
    if (
      !parsed.success ||
      this.current === null ||
      !codexHostMatchesLiveInput(this.current, parsed.data)
    ) {
      return this.failure("SETTINGS_INPUT_INVALID");
    }
    return this.mutate((settings) =>
      withCodexHostLiveVerification(settings, parsed.data, () => this.now()),
    );
  }

  async recordCodexAgentVerification(input: unknown): Promise<MutationResult> {
    const parsed = CodexAgentVerificationFieldsSchema.safeParse(input);
    if (
      !parsed.success ||
      this.current === null ||
      !codexAgentVerificationAdmitted(this.current, parsed.data)
    ) {
      return this.failure("SETTINGS_INPUT_INVALID");
    }
    return this.mutate((settings) =>
      withCodexAgentVerification(settings, parsed.data, () => this.now()),
    );
  }

  async recordCodexAgentFailure(input: unknown): Promise<MutationResult> {
    const parsed = codexAgentFailureSchema.safeParse(input);
    if (!parsed.success || this.current?.nativeHosts.codex == null) {
      return this.failure("SETTINGS_INPUT_INVALID");
    }
    return this.mutate((settings) =>
      withCodexAgentFailure(settings, parsed.data),
    );
  }

  async recordCodexHostLiveFailure(input: unknown): Promise<MutationResult> {
    const parsed = codexHostLiveFailureSchema.safeParse(input);
    if (!parsed.success || this.current?.nativeHosts.codex == null) {
      return this.failure("SETTINGS_INPUT_INVALID");
    }
    return this.mutate((settings) =>
      withCodexHostLiveFailure(settings, parsed.data),
    );
  }

  async recordCodexHostFailure(input: unknown): Promise<MutationResult> {
    const parsed = codexHostFailureSchema.safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.mutateCodexHost((settings) =>
      withCodexHostFailure(settings, parsed.data),
    );
  }

  async clearCodexHost(): Promise<MutationResult> {
    return this.mutateCodexHost(withoutCodexHost);
  }

  async markSetupVisited(step: unknown): Promise<MutationResult> {
    const parsed = SetupStepIdSchema.safeParse(step);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.mutate((settings) => ({
      ...settings,
      revision: settings.revision + 1,
      setup: {
        ...settings.setup,
        [parsed.data]: { ...settings.setup[parsed.data], visited: true },
      },
    }));
  }

  async setSetupJourney(
    input: unknown,
    // Trusted main-process predicate only; never taken from the IPC payload.
    isComplete?: (settings: ProductSettings) => boolean,
  ): Promise<MutationResult> {
    const parsed = z
      .strictObject({
        currentStep: SetupStepIdSchema,
        dismissed: z.boolean(),
      })
      .safeParse(input);
    if (!parsed.success) return this.failure("SETTINGS_INPUT_INVALID");
    return this.exclusive(async () => {
      const complete = () => {
        try {
          return this.current !== null && isComplete?.(this.current) === true;
        } catch {
          return false;
        }
      };
      // Finish is a durable presentation fact. Reviewing a step or losing live
      // receipts must not revoke it; only a FIRST Finish needs current proof.
      const completing =
        parsed.data.dismissed && this.current?.setup.journey.dismissed !== true;
      if (completing && !complete()) return this.failure("SETUP_INCOMPLETE");
      return this.mutate(
        (settings) => ({
          ...settings,
          revision: settings.revision + 1,
          setup: {
            ...settings.setup,
            [settings.setup.journey.currentStep]: {
              ...settings.setup[settings.setup.journey.currentStep],
              visited: true,
            },
            journey: {
              ...parsed.data,
              dismissed:
                settings.setup.journey.dismissed || parsed.data.dismissed,
            },
            [parsed.data.currentStep]: {
              ...settings.setup[parsed.data.currentStep],
              visited: true,
            },
          },
        }),
        {
          assertBeforePublication: () => {
            if (completing && !complete()) throw new SetupIncomplete();
          },
        },
      );
    });
  }

  private exclusive<T>(work: () => Promise<T>): Promise<T> {
    if (this.turn.getStore()) return work();
    const run = this.tail.then(() => this.turn.run(true, work));
    this.tail = run.catch(() => undefined);
    return run;
  }

  private mutate(
    transform: (settings: ProductSettings) => ProductSettings,
    fence: StoreWriteFence = {},
    allowProvenAppPendingResolution = false,
  ): Promise<MutationResult> {
    return this.exclusive(() =>
      this.commit(transform, fence, false, allowProvenAppPendingResolution),
    );
  }

  // Go decides the change over this exact revision, then the one writer takes
  // it. The answer is never applied to any other document, and without an
  // answer nothing is written.
  private ruled(
    change: () => SettingsChange,
    options: Readonly<{
      // An unchanged choice writes nothing. Otherwise the document is written
      // as it is, so that the invalidation before every write still runs.
      skipUnchanged?: boolean;
      // The caller's admission, asked again once Go has answered.
      admit?: () => boolean;
      // What the answered document must hold to be this change's answer.
      holds?: (next: ProductSettings, before: ProductSettings) => boolean;
      fence?: StoreWriteFence;
      provenPending?: boolean;
      adopt?: boolean;
    }> = {},
  ): Promise<MutationResult> {
    return this.exclusive(async () => {
      const original = this.current;
      if (original === null) return this.failure("SETTINGS_UNAVAILABLE");
      if (!this.settingsRules) return this.failure("SETTINGS_UNAVAILABLE");
      let patch: string;
      let next: ProductSettings;
      try {
        const before = this.fenceTaskSource(original);
        const ruling = await this.settingsRules(
          before.revision,
          settingsFacts(before),
          settingsCommand(change()),
        );
        if (ruling.status === "refused")
          return this.failure(ruledRefusal(ruling.code));
        patch = ruling.patch;
        next = withPatch(before, patch);
        if (options.holds && !options.holds(next, before))
          return this.failure("SETTINGS_UNAVAILABLE");
      } catch {
        return this.failure("SETTINGS_UNAVAILABLE");
      }
      if (this.current !== original)
        return this.failure("AUTHORITY_CHANGE_IN_PROGRESS");
      if (options.admit && !options.admit())
        return this.failure("AUTHORITY_CHANGE_IN_PROGRESS");
      if (options.skipUnchanged && patch === "{}")
        return { ok: true, snapshot: this.snapshot() };
      return this.commit(
        () => next,
        options.fence,
        false,
        options.provenPending,
        options.adopt,
      );
    });
  }

  private fenceTaskSource(settings: ProductSettings): ProductSettings {
    const floor = this.taskSourceWithdrawalGeneration;
    if (floor === null) return settings;
    const host = settings.nativeHosts.codex;
    if (
      !host?.taskSource &&
      settings.nativeHosts.taskRoute === null &&
      settings.nativeHosts.generation >= floor
    )
      return settings;
    return {
      ...settings,
      nativeHosts: {
        ...settings.nativeHosts,
        generation: Math.max(settings.nativeHosts.generation, floor),
        codex: host ? { ...host, taskSource: null } : null,
        taskRoute: null,
      },
    };
  }

  // Keep withdrawal through every recovery readback. Only a trusted host mutation
  // with successful durable readback can release this in-process Task fence.
  private mutateCodexHost(
    transform: (settings: ProductSettings) => ProductSettings,
  ): Promise<MutationResult> {
    return this.exclusive(async () => {
      const result = await this.commit(
        (settings) => {
          const candidate = transform(settings);
          const previous = settings.nativeHosts.codex?.taskSource;
          const next = candidate.nativeHosts.codex?.taskSource;
          const taskChanged =
            (previous != null ||
              next != null ||
              settings.nativeHosts.taskRoute !== null) &&
            (settings.nativeHosts.generation !==
              candidate.nativeHosts.generation ||
              JSON.stringify(previous?.evidence ?? null) !==
                JSON.stringify(next?.evidence ?? null) ||
              previous?.localVerification.buildId !==
                next?.localVerification.buildId ||
              JSON.stringify(settings.nativeHosts.taskRoute) !==
                JSON.stringify(candidate.nativeHosts.taskRoute));
          if (taskChanged)
            this.taskSourceWithdrawalGeneration = Math.max(
              this.taskSourceWithdrawalGeneration ?? 0,
              settings.nativeHosts.generation + 1,
              candidate.nativeHosts.generation,
            );
          return candidate;
        },
        {},
        true,
      );
      if (result.ok) this.taskSourceWithdrawalGeneration = null;
      if (this.current) this.current = this.fenceTaskSource(this.current);
      return { ...result, snapshot: this.snapshot() };
    });
  }

  private assertCurrentSettings(expected: ProductSettings): void {
    this.delivery.assertCurrent(expected);
  }

  private async computerAuthorityChanged(
    before: ProductSettings,
    candidate: ProductSettings,
    original: ProductSettings,
  ): Promise<boolean> {
    this.assertCurrentSettings(original);
    // Before the native publication owner is attached there is no serving
    // authority to withdraw. This is startup/local persistence, not TS policy.
    if (!this.withdrawComputerAuthority) return false;
    if (
      JSON.stringify(ownerSettingsComputerApproval(before, 0)) !==
      JSON.stringify(ownerSettingsComputerApproval(candidate, 0))
    )
      return true;
    if (!this.taskSettingsCompare)
      throw new Error("TASK_CURRENT_SETTINGS_UNAVAILABLE");
    const changed = await this.taskSettingsCompare(
      structuredClone(before),
      structuredClone(candidate),
    );
    this.assertCurrentSettings(original);
    if (typeof changed !== "boolean")
      throw new Error("TASK_CURRENT_SETTINGS_UNAVAILABLE");
    return changed;
  }

  private async commit(
    transform: (settings: ProductSettings) => ProductSettings,
    fence: StoreWriteFence = {},
    freshTaskSource = false,
    allowProvenAppPendingResolution = false,
    adoptRecoveredReadBack = false,
  ): Promise<MutationResult> {
    if (this.current === null) return this.failure("SETTINGS_UNAVAILABLE");
    const original = this.current;
    const before = structuredClone(this.fenceTaskSource(original));
    let candidate: ProductSettings;
    try {
      const transformed = ProductSettingsSchema.parse(transform(before));
      const connectorInvalidated = invalidateStaleConnectorRuntime(
        carriedConnectorRuntime(
          before,
          invalidateUnboundComputerVerification(transformed),
        ),
      );
      const sourceInvalidated = invalidateStaleCodexTaskSource(
        invalidateStaleAgentVerification(connectorInvalidated),
      );
      const fenced = freshTaskSource
        ? sourceInvalidated
        : this.fenceTaskSource(sourceInvalidated);
      // A write that clears a capturable live attachment keeps it as the
      // last verified one, so an older profile never loses its only proof.
      const invalidated = withLastVerifiedAttachmentKept(before, fenced);
      candidate = ProductSettingsSchema.parse(
        invalidated !== transformed && invalidated.revision === before.revision
          ? { ...invalidated, revision: before.revision + 1 }
          : invalidated,
      );
    } catch {
      return this.failure("SETTINGS_INPUT_INVALID");
    }
    // Generic Computer/Settings mutations also pass through this owner. An
    // authority generation change must not erase an uncertain connector write
    // as a side effect of normal stale-runtime invalidation after restart.
    const originalRuntime = before.connectors.secureMcp.runtime;
    // A new file mark moves only the runtime's computer generation: the same
    // uncertain write is still recorded, so it must not refuse the mark.
    const marked =
      !before.setup.computer.outcomeUnknown &&
      candidate.setup.computer.outcomeUnknown;
    const identity = (runtime: typeof originalRuntime) =>
      JSON.stringify(
        marked && runtime ? { ...runtime, computerGeneration: 0 } : runtime,
      );
    const runtimeChanged =
      identity(candidate.connectors.secureMcp.runtime) !==
      identity(originalRuntime);
    const pendingCleared =
      before.setup.connect.outcomeUnknown &&
      !candidate.setup.connect.outcomeUnknown;
    if (
      (originalRuntime?.state === "outcome_unknown" &&
        (runtimeChanged || pendingCleared)) ||
      (before.setup.connect.outcomeUnknown &&
        ((runtimeChanged &&
          !(
            before.connectors.secureMcp.appVerificationPending === true &&
            candidate.connectors.secureMcp.appVerificationPending === true
          )) ||
          (pendingCleared && !allowProvenAppPendingResolution)))
    )
      return this.failure("CONNECTOR_RUNTIME_OUTCOME_UNKNOWN");
    let storeCalled = false;
    // True only between a completed save and a verified first readback. A
    // failure in that window may be recovered by one exact fallback read; a
    // failure anywhere else (the save, the publication) never is.
    let awaitingReadBack = false;
    let publication: ComputerSettingsPublication | undefined;
    // Everything after a verified readback: the same steps whether the readback
    // succeeded the first time or the fallback read recovered the exact
    // document.
    // The asynchronous half: the publication, if any.
    const publishVerified = async (
      readBack: ProductSettings,
    ): Promise<void> => {
      if (this.delivery.fenced)
        throw new Error("SETTINGS_WRITE_OUTCOME_UNKNOWN");
      if (publication) {
        this.delivery.holdWithdrawal(false);
        try {
          await publication.publish(structuredClone(readBack));
        } catch (error) {
          if (this.delivery.attached)
            this.delivery.retainAuthorityFailure(error);
          throw error;
        }
      }
    };
    // The synchronous half, run in commit's own frame right before it
    // returns: no suspension may separate the last fence check from the
    // success it reports.
    const settleVerified = (readBack: ProductSettings): MutationResult => {
      if (this.delivery.fenced)
        throw new Error("SETTINGS_WRITE_OUTCOME_UNKNOWN");
      this.current = readBack;
      this.currentError = null;
      return { ok: true, snapshot: this.snapshot() };
    };
    try {
      // Compare every final policy projection, including indirect verification
      // invalidation. Command-name lists cannot cover all authority changes.
      const changed = await this.computerAuthorityChanged(
        before,
        candidate,
        original,
      );
      if (changed && this.withdrawComputerAuthority) {
        try {
          publication = await this.withdrawComputerAuthority();
          this.delivery.holdWithdrawal(true);
        } catch (error) {
          if (this.delivery.attached)
            this.delivery.retainAuthorityFailure(error);
          throw error;
        }
      }
      this.assertCurrentSettings(original);
      storeCalled = true;
      await this.store.save(candidate, {
        beforeWrite: async () => {
          await fence.beforeWrite?.();
          this.assertCurrentSettings(original);
        },
        assertBeforePublication: () => {
          this.assertCurrentSettings(original);
          fence.assertBeforePublication?.();
        },
      });
      awaitingReadBack = true;
      const readBack = await this.store.load();
      if (
        readBack === null ||
        JSON.stringify(readBack) !== JSON.stringify(candidate)
      ) {
        throw new Error("SETTINGS_READ_BACK_FAILED");
      }
      awaitingReadBack = false;
      await publishVerified(readBack);
      return settleVerified(readBack);
    } catch (error) {
      if (this.delivery.fenced) {
        this.delivery.latchLoss();
        return this.failure("SETTINGS_WRITE_FAILED");
      }
      if (!storeCalled) return this.failure("SETTINGS_WRITE_FAILED");
      // The save may have landed before its read-back failed; what the disk
      // holds is the truth, and the snapshot taken before is only a fallback.
      // A durable mismatch already read the document the disk holds; adopt it
      // rather than the stale cache if the reload fails too.
      const reloaded = await this.store.load().catch(() => null);
      const fallback =
        reloaded ??
        (error instanceof SettingsDurableSourceChanged
          ? error.durable
          : null) ??
        before;
      if (this.delivery.fenced) {
        this.delivery.latchLoss();
        return this.failure("SETTINGS_WRITE_FAILED");
      }
      this.current = this.fenceTaskSource(fallback);
      // Credential settlement only: the save landed and only its first readback
      // failed. When the fallback read returns exactly the saved document, that
      // is the same proof the first readback would have given, so report the
      // write as applied; the credential owner would otherwise lose the
      // recovery identity of a fence the document no longer holds. Anything
      // else, or a fallback that failed, keeps the failure. A write that withdrew
      // Computer authority keeps its stricter rule: no publication after a
      // failed first readback.
      if (
        adoptRecoveredReadBack &&
        awaitingReadBack &&
        publication === undefined &&
        reloaded !== null &&
        JSON.stringify(reloaded) === JSON.stringify(candidate)
      ) {
        try {
          await publishVerified(reloaded);
          return settleVerified(reloaded);
        } catch {
          if (this.delivery.fenced) this.delivery.latchLoss();
          return this.failure("SETTINGS_WRITE_FAILED");
        }
      }
      // A fence refusal is not a write failure: nothing was written at all,
      // and the caller gets the reason rather than a generic disk error.
      if (error instanceof SetupIncomplete)
        return this.failure("SETUP_INCOMPLETE");
      if (error instanceof WorkspaceEditLeaseLost) {
        return this.failure("WORKSPACE_MUTATION_PROMOTION_PENDING");
      }
      return this.failure("SETTINGS_WRITE_FAILED");
    }
  }

  private failure(
    error: Extract<MutationResult, { ok: false }>["error"],
  ): MutationResult {
    return { ok: false, error, snapshot: this.snapshot() };
  }
}
