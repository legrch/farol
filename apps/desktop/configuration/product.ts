import { AsyncLocalStorage } from "node:async_hooks";
import { randomUUID } from "node:crypto";
import os from "node:os";
import {
  defaultSettings,
  settingsError,
} from "../../../src/apps/desktop/settings/rules";
import {
  ProductConfigurationSnapshotSchema,
  ProductSettingsSchema,
  type ProductConfigurationSnapshot,
  type ProductSettings,
  type WorkspaceGitMetadata,
  type WorkspaceRootIdentity,
} from "../../../src/pkg/product-settings/contract";
import type { SettingsDocuments, SettingsReply } from "../bridge/settings";
import type {
  TaskModelPolicyResolution,
  TaskModelPolicyResolver,
} from "../bridge/policy";
import type { TaskSelectionRequest } from "../../../src/pkg/owner-config/contract";
import {
  WORKSPACE_DRIFT_NEEDS_ACTION,
  workspaceCheckEvidence,
  type MutationResult,
  type ProductSettingsStoreOptions,
  type OriginalStopSelection,
  type OriginalStopSettingsAck,
  type OriginalStopSettingsResult,
  type ProductConfigurationDependencies,
} from "./input";
import { ProductSettingsStore } from "./store";

export {
  ProductSettingsStore,
  WORKSPACE_DRIFT_NEEDS_ACTION,
  workspaceCheckEvidence,
};
export type {
  ProductSettingsStoreOptions,
  OriginalStopSelection,
  OriginalStopSettingsAck,
  OriginalStopSettingsResult,
  ProductConfigurationDependencies,
};

// The desktop's view of the settings document. Go is its only writer and the
// only judge of it: each method here asks for one change and shows the answer.
// Nothing is written, repaired or decided by this process.

/** What the service asks of the core; see bridge/settings. */
export type SettingsLink = Pick<
  SettingsDocuments,
  "change" | "clear" | "release" | "stopped" | "follow"
>;

type Refused = Extract<MutationResult, { ok: false }>["error"];

// The codes the renderer knows. Another refusal reads as unavailable.
const REFUSALS: readonly Refused[] = [
  "SETTINGS_UNAVAILABLE",
  "SETTINGS_INPUT_INVALID",
  "SETUP_INCOMPLETE",
  "AUTHORITY_CHANGE_IN_PROGRESS",
  "SETTINGS_WRITE_FAILED",
  "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
  "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
  "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
  "WORKSPACE_NOT_FOUND",
  "WORKSPACE_SELECTION_PROTECTED",
  "WORKSPACE_ROOT_CHANGED",
  "WORKSPACE_MUTATION_NOT_PENDING",
  "WORKSPACE_MUTATION_PROMOTION_PENDING",
];

// An unknown answer never reads as a refusal: the change may be saved.
function failureOf(reply: SettingsReply): Refused {
  const known = REFUSALS.find((code) => code === reply.code);
  if (reply.status === "refused") return known ?? "SETTINGS_UNAVAILABLE";
  return known?.endsWith("_OUTCOME_UNKNOWN") ? known : "SETTINGS_WRITE_FAILED";
}

// A settlement result that also says the durable document had moved on, so the
// credential owner can drop recovery it can no longer prove it owns.
export type CredentialSettlementResult = MutationResult &
  Readonly<{ durableSourceChanged?: true }>;

const members = (value: unknown): Record<string, unknown> =>
  value !== null && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : { value };

// Go sends the document's own bytes as base64. Anything else, bytes that are no
// UTF-8 and text that is no JSON are no settings document.
function parsedDocument(encoded: string): unknown {
  const bytes = Buffer.from(encoded, "base64");
  if (bytes.toString("base64") !== encoded) return undefined;
  try {
    return JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes));
  } catch {
    return undefined;
  }
}

export class ProductConfigurationService {
  private readonly now: () => string;
  private readonly id: () => string;
  private readonly homeDirectory: string;
  private readonly computerId: () => string | null;
  private readonly taskModelPolicy: TaskModelPolicyResolver | undefined;
  private link: SettingsLink | undefined;
  // The last document Go answered, replaced whole and never edited.
  private held: ProductSettings | null = null;
  private fault: ProductConfigurationSnapshot = settingsError(null);
  // One request at a time, in the order the callers made them. Re-entrant, so
  // a method that checks and then asks holds one turn, not two.
  private readonly turn = new AsyncLocalStorage<true>();
  private tail: Promise<unknown> = Promise.resolve();

  constructor(
    private readonly store: ProductSettingsStore,
    dependencies: ProductConfigurationDependencies = {},
  ) {
    this.now = dependencies.now ?? (() => new Date().toISOString());
    this.id = dependencies.id ?? randomUUID;
    this.homeDirectory = dependencies.homeDirectory ?? os.homedir();
    this.computerId = dependencies.computerId ?? (() => null);
    this.taskModelPolicy = dependencies.taskModelPolicy;
  }

  // Trusted boot composition only, once the core runs.
  attachDocuments(link: SettingsLink, announced: () => void = () => {}): void {
    if (this.link) throw new Error("COMPUTER_AUTHORITY_ALREADY_BOUND");
    this.link = link;
    link.follow((state) => this.show(state), announced);
  }

  // What the core is started from: the saved document, read without creating,
  // repairing or migrating anything. A first run shows the defaults Go is about
  // to write.
  async initialize(): Promise<void> {
    if (this.link) return;
    let saved: ProductSettings | null = null;
    try {
      saved = await this.store.loadExisting();
    } catch (error) {
      // An absent state directory holds no settings yet.
      if ((error as NodeJS.ErrnoException).code !== "ENOENT") {
        this.held = null;
        this.fault = settingsError(error);
        return;
      }
    }
    this.held = saved ?? defaultSettings(() => this.computerId() ?? this.id());
  }

  snapshot(): ProductConfigurationSnapshot {
    return ProductConfigurationSnapshotSchema.parse(
      this.held === null
        ? this.fault
        : { status: "ready", settings: structuredClone(this.held) },
    );
  }

  async captureLiveAttachment(): Promise<MutationResult> {
    return this.ask("capture", {});
  }

  async updateGeneral(input: unknown): Promise<MutationResult> {
    return this.ask("general", input);
  }

  async recordSecureMcpTunnelClient(input: unknown): Promise<MutationResult> {
    return this.ask("selectClient", input);
  }

  async configureSecureMcpTunnel(input: unknown): Promise<MutationResult> {
    return this.ask("selectTunnel", input);
  }

  // The credential file is a separate durable writer. Go fences connector use
  // before its replacement begins.
  async beginSecureMcpCredentialChange(): Promise<MutationResult> {
    return this.ask("beginCredential", {});
  }

  async completeSecureMcpCredentialChange(
    input: unknown,
    expectedGeneration: number,
    expectedRevision?: number,
  ): Promise<CredentialSettlementResult> {
    return this.settle("completeCredential", {
      ...members(input),
      generation: expectedGeneration,
      revision: expectedRevision,
    });
  }

  async releaseSecureMcpCredentialChange(expected: {
    generation: number;
    revision: number;
  }): Promise<CredentialSettlementResult> {
    return this.settle("releaseCredential", {
      generation: expected.generation,
      revision: expected.revision,
    });
  }

  async selectSecureMcpChatGptApp(input: unknown): Promise<MutationResult> {
    return this.ask("selectApp", input);
  }

  async recordSecureMcpCredential(
    credential: unknown,
  ): Promise<MutationResult> {
    return this.ask("recordCredential", { credential });
  }

  async recordSecureMcpRuntime(input: unknown): Promise<MutationResult> {
    return this.ask("observeRuntime", input);
  }

  async recordSecureMcpChallenge(input: unknown): Promise<MutationResult> {
    return this.ask("prepareChallenge", input);
  }

  async recordSecureMcpAttachment(input: unknown): Promise<MutationResult> {
    return this.ask("attach", input);
  }

  // The one stopped publication of the original durable stop. Go records the
  // stop's settings intent in its journal before it saves anything; the caller
  // holds its admission for the whole call.
  async commitOriginalStoppedSettings(
    parentOperationId: string,
    selection: OriginalStopSelection,
    current: () => boolean,
  ): Promise<OriginalStopSettingsResult> {
    return this.exclusive(async () => {
      if (!this.link || !current()) return { status: "not_written" };
      const reply = await this.link.stopped({
        parentOperationId,
        effectId: selection.effectId,
        expectedRevision: String(selection.expectedRevision),
        expectedDigest: selection.expectedDigest,
        computerGeneration: String(selection.computerGeneration),
        connectorGeneration: String(selection.connectorGeneration),
        consentDigest: selection.consentDigest,
        now: this.now(),
      });
      if (reply.status === "refused") return { status: "not_written" };
      const snapshot = this.snapshot();
      if (
        reply.status !== "done" ||
        !reply.receipt ||
        snapshot.status !== "ready" ||
        !current()
      )
        return { status: "unknown" };
      return {
        status: "committed",
        settings: snapshot.settings,
        receipt: reply.receipt,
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
    return this.ask("publishStop", {
      refusal: resumeRefusal,
      purpose,
      revision: expectedRevision,
    });
  }

  async addReadonlyWorkspace(input: unknown): Promise<MutationResult> {
    return this.addWorkspace(input, "read");
  }

  async addWorkspace(
    input: unknown,
    access: "read" | "write",
  ): Promise<MutationResult> {
    return this.ask("add", {
      ...members(input),
      id: this.id(),
      home: this.homeDirectory,
      access,
    });
  }

  async renameComputer(input: unknown): Promise<MutationResult> {
    return this.ask("rename", { name: input });
  }

  async removeWorkspace(workspaceId: string): Promise<MutationResult> {
    return this.ask("remove", { workspaceId });
  }

  async updateWorkspaceExclusions(
    workspaceId: string,
    input: unknown,
  ): Promise<MutationResult> {
    return this.ask("exclude", { workspaceId, excludedPaths: input });
  }

  async updateWorkspaceAccess(
    workspaceId: string,
    access: "read" | "write",
  ): Promise<MutationResult> {
    return this.ask("access", { workspaceId, access });
  }

  async updateWorkspaceGitHistory(
    workspaceId: string,
    approved: boolean,
  ): Promise<MutationResult> {
    return this.ask("history", { workspaceId, approved });
  }

  async updateComputerCommands(input: unknown): Promise<MutationResult> {
    return this.ask("commands", { commands: input });
  }

  async updateComputerFilePolicy(input: unknown): Promise<MutationResult> {
    return this.ask("policy", { filePolicy: input });
  }

  async recordSecureMcpAppPending(
    runtimeGeneration: string,
  ): Promise<MutationResult> {
    return this.ask("recordPending", { runtimeGeneration });
  }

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
    return this.ask("clearPending", {
      tunnelId: expected.tunnelId,
      connectorGeneration: expected.connectorGeneration,
      computerGeneration: expected.computerGeneration,
      runtimeGeneration: expected.runtimeGeneration,
      challengeSha256: expected.challengeSha256,
      buildId: expected.buildId,
      workspaceId: expected.workspaceId,
    });
  }

  async recordFolderAccessCheck(
    workspaceId: string,
    expectedGeneration: number,
    buildId: string,
    rootIdentity: WorkspaceRootIdentity,
    success: boolean,
    issuedCheckId?: string,
    writableByOthers?: true,
  ): Promise<MutationResult> {
    return this.ask("check", {
      workspaceId,
      expectedGeneration,
      buildId,
      checkId: issuedCheckId,
      rootIdentity,
      success,
      writableByOthers,
      at: this.now(),
    });
  }

  async bindWorkspaceRootIdentity(
    workspaceId: string,
    expectedRevision: number,
    expectedRoot: string,
    rootIdentity: WorkspaceRootIdentity,
  ): Promise<MutationResult> {
    return this.ask("bind", {
      workspaceId,
      expectedRevision,
      expectedRoot,
      rootIdentity,
    });
  }

  // A saved folder's directory identity no longer matches its binding. The
  // withdrawal is conditioned on exactly what the caller observed: the folder's
  // stored identity and its check evidence (from workspaceCheckEvidence).
  async withdrawDriftedWorkspaceChecks(
    drifted: readonly Readonly<{
      workspaceId: string;
      root: string;
      rootIdentity: WorkspaceRootIdentity;
      observed: string;
    }>[],
    // The caller's admission (Quit), asked right before the request leaves.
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
    return this.ask("drift", { drifted: observed }, { admit: admissionOpen });
  }

  // Owner verification is when a workspace's folder is bound.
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
    const at = this.now();
    return this.ask(
      "verify",
      {
        ...members(input),
        workspaceId,
        checkId: observed.checkId,
        checkedAt: at,
        verifiedAt: at,
        rootIdentity: observed.rootIdentity,
        writableByOthers: observed.writableByOthers,
        expectedGeneration: observed.expectedGeneration,
        expectedRoot: observed.expectedRoot,
        gitMetadata: observed.gitMetadata,
      },
      { revision: observed.expectedRevision },
    );
  }

  // A pending record of an older delivery is cleared here; Go's own is cleared
  // only through its exact receipt.
  clearPendingWorkspaceEdit(operationId: string): Promise<MutationResult> {
    return this.exclusive(async () =>
      this.link
        ? this.result(await this.link.clear(operationId))
        : this.failure("SETTINGS_UNAVAILABLE"),
    );
  }

  recordComputerMutationOutcomeUnknown(
    workspaceId: string,
  ): Promise<MutationResult> {
    return this.ask("uncertain", { workspaceId });
  }

  // The host's withSettingsEditLease finally gives up the hold after the effect
  // outcome. Repeated release, or no hold, is a no-op.
  async releaseWorkspaceEditLease(operationId: string): Promise<void> {
    await this.link?.release(operationId);
  }

  async recordChatGptObservation(
    input: unknown,
    preserveOutcomeUnknown = false,
  ): Promise<MutationResult> {
    return this.ask("observeChatGpt", {
      observation: input,
      preserve: preserveOutcomeUnknown,
    });
  }

  async recordCodexHost(input: unknown): Promise<MutationResult> {
    return this.ask("codexHost", input);
  }

  // A read over the revision shown: no adapter recomputes policy when Go is
  // absent or a reply is lost.
  resolveTaskModel(
    request: TaskSelectionRequest,
  ): Promise<TaskModelPolicyResolution> {
    const captured = structuredClone(request);
    return this.exclusive(async () => {
      const current = this.held;
      if (!current || !this.taskModelPolicy) return { status: "unavailable" };
      try {
        const result = await this.taskModelPolicy(
          current.revision,
          structuredClone(current.tasks ?? null),
          captured,
        );
        if (this.held !== current) return { status: "unavailable" };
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
    return this.ask("codexRoute", input, {
      revision: expectedRevision ?? this.held?.revision,
    });
  }

  async clearCodexTaskRoute(): Promise<MutationResult> {
    return this.ask("clearCodexRoute", {});
  }

  async recordCodexHostLiveVerification(
    input: unknown,
  ): Promise<MutationResult> {
    return this.ask("codexLive", input);
  }

  async recordCodexAgentVerification(input: unknown): Promise<MutationResult> {
    return this.ask("codexAgent", input);
  }

  async recordCodexAgentFailure(input: unknown): Promise<MutationResult> {
    return this.ask("codexAgentFailure", { failure: input });
  }

  async recordCodexHostLiveFailure(input: unknown): Promise<MutationResult> {
    return this.ask("codexLiveFailure", { failure: input });
  }

  async recordCodexHostFailure(input: unknown): Promise<MutationResult> {
    return this.ask("codexHostFailure", { failure: input });
  }

  async clearCodexHost(): Promise<MutationResult> {
    return this.ask("clearCodexHost", {});
  }

  async markSetupVisited(step: unknown): Promise<MutationResult> {
    return this.ask("visitStep", { step });
  }

  async setSetupJourney(
    input: unknown,
    // Trusted main-process predicate only; never taken from the IPC payload.
    isComplete?: (settings: ProductSettings) => boolean,
  ): Promise<MutationResult> {
    const value = members(input);
    return this.exclusive(async () => {
      const current = this.held;
      // Finish is a durable presentation fact. Reviewing a step or losing live
      // receipts must not revoke it; only a first Finish needs current proof,
      // and Go writes it over the revision that proof was taken of.
      const completing =
        value.dismissed === true && current?.setup.journey.dismissed !== true;
      let complete = false;
      if (completing)
        try {
          complete =
            current !== null && isComplete?.(structuredClone(current)) === true;
        } catch {
          complete = false;
        }
      if (completing && !complete) return this.failure("SETUP_INCOMPLETE");
      return this.ask(
        "journey",
        { ...value, complete },
        { revision: completing ? current?.revision : undefined },
      );
    });
  }

  // Go's state, parsed once at this boundary.
  private show(state: { document?: string; error?: string }): void {
    if (state.document === undefined) {
      this.held = null;
      this.fault = settingsError(new Error(state.error));
      return;
    }
    const parsed = ProductSettingsSchema.safeParse(
      parsedDocument(state.document),
    );
    this.held = parsed.success ? parsed.data : null;
    this.fault = settingsError(new Error("SETTINGS_CORRUPT"));
  }

  private exclusive<T>(work: () => Promise<T>): Promise<T> {
    if (this.turn.getStore()) return work();
    const run = this.tail.then(() => this.turn.run(true, work));
    this.tail = run.catch(() => undefined);
    return run;
  }

  // One change of the document, asked once.
  private ask(
    kind: string,
    input: unknown,
    options: Readonly<{
      revision?: number | undefined;
      admit?: () => boolean;
    }> = {},
  ): Promise<MutationResult> {
    return this.exclusive(async () => {
      if (!this.link) return this.failure("SETTINGS_UNAVAILABLE");
      if (options.admit && !options.admit())
        return this.failure("AUTHORITY_CHANGE_IN_PROGRESS");
      return this.result(
        await this.link.change(
          kind,
          this.now(),
          JSON.stringify(input) ?? "null",
          options.revision,
        ),
      );
    });
  }

  // A credential settlement is admitted against a shown document; Go writes it
  // only over that same durable one.
  private settle(
    kind: string,
    input: object,
  ): Promise<CredentialSettlementResult> {
    return this.exclusive(async () => {
      if (this.held === null)
        return this.failure("CONNECTOR_RUNTIME_OUTCOME_UNKNOWN");
      if (!this.link) return this.failure("SETTINGS_UNAVAILABLE");
      const reply = await this.link.change(
        kind,
        this.now(),
        JSON.stringify(input),
      );
      const result = this.result(reply);
      return reply.sourceChanged
        ? { ...result, durableSourceChanged: true as const }
        : result;
    });
  }

  private result(reply: SettingsReply): MutationResult {
    return reply.status === "done"
      ? { ok: true, snapshot: this.snapshot() }
      : this.failure(failureOf(reply));
  }

  private failure(error: Refused): MutationResult {
    return { ok: false, error, snapshot: this.snapshot() };
  }
}
