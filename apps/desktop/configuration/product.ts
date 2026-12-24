import { AsyncLocalStorage } from "node:async_hooks";
import { randomUUID } from "node:crypto";
import {
  defaultSettings,
  settingsError,
} from "../../../src/apps/desktop/settings/rules";
import {
  ProductConfigurationResultSchema,
  ProductConfigurationSnapshotSchema,
  ProductSettingsSchema,
  type ProductConfigurationResult,
  type ProductConfigurationSnapshot,
  type ProductSettings,
} from "../../../src/pkg/product-settings/contract";
import type {
  CustodyCalls,
  CustodyReply,
  SettingsDocuments,
  SettingsReply,
} from "../bridge/settings";
import type {
  SettingsDocumentChange,
  SettingsDocumentState,
} from "../bridge/wire";
import { notSaved, unrecordedEffect } from "../connector/unrecorded";
import type {
  TaskModelPolicyResolution,
  TaskModelPolicyResolver,
} from "../bridge/policy";
import type { TaskSelectionRequest } from "../../../src/pkg/owner-config/contract";
import type {
  MutationResult,
  ProductSettingsStoreOptions,
  ProductConfigurationDependencies,
} from "./input";
import { ProductSettingsStore } from "./store";

export { ProductSettingsStore };
export type { ProductSettingsStoreOptions, ProductConfigurationDependencies };

// The desktop's view of the settings document. Go is its only writer and the
// only judge of it: each method here asks for one change and shows the answer.
// Nothing is written, repaired or decided by this process. A change of the
// Computer's authority is none of these: it is asked in configuration/authority.

/** What the service asks of the core; see bridge/settings. */
export type SettingsLink = Pick<
  SettingsDocuments,
  "change" | "follow" | "custody" | "settled"
>;

type Refused = Extract<MutationResult, { ok: false }>["error"];
type CustodyRefused = Extract<
  ProductConfigurationResult,
  { ok: false }
>["error"];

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

// What a lost or unknown answer of each command of the key's owner reads as,
// where its own code would read as a refusal.
const CUSTODY_UNKNOWN = {
  configure: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
  attempted: "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE",
  claim: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
  clear: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
  attach: "SETTINGS_WRITE_FAILED",
  settle: "SETTINGS_WRITE_FAILED",
} as const satisfies Record<keyof CustodyCalls, CustodyRefused>;

// A code of the key's owner that the renderer knows.
function custodyFailure(
  call: keyof CustodyCalls,
  reply: CustodyReply,
): CustodyRefused {
  const known =
    ProductConfigurationResultSchema.options[1].shape.error.safeParse(
      reply.code,
    ).data;
  if (reply.status === "refused")
    return notSaved(known ?? "SETTINGS_UNAVAILABLE");
  return unrecordedEffect(
    known ?? CUSTODY_UNKNOWN[call],
    CUSTODY_UNKNOWN[call],
  );
}

// An unknown answer never reads as a refusal: the change may be saved.
function failureOf(reply: SettingsReply): Refused {
  const known = REFUSALS.find((code) => code === reply.code);
  if (reply.status === "refused")
    return notSaved(known ?? "SETTINGS_UNAVAILABLE");
  return known?.endsWith("_OUTCOME_UNKNOWN") ? known : "SETTINGS_WRITE_FAILED";
}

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

const CHANGE_NOT_SAVED = "SETTINGS_CHANGE_NOT_SAVED";

type Stays = Extract<
  ProductConfigurationSnapshot,
  { status: "ready" }
>["accessStays"];

const parsedInput = (input: string): unknown => {
  try {
    return JSON.parse(input);
  } catch {
    return undefined;
  }
};

/**
 * What the owner's open changes were to take away and the saved settings still
 * allow. Nothing where that is not one folder, or the writing in one: he looks
 * at the folders himself then.
 */
function staysAllowed(
  saved: ProductSettings,
  open: readonly SettingsDocumentChange[],
): Readonly<{ accessStays?: Stays }> {
  const stays = new Map<string, NonNullable<Stays>>();
  for (const { kind, input } of open) {
    if (kind === "rename") continue;
    const { workspaceId, access } = members(parsedInput(input));
    if (kind === "access" && access === "write") continue;
    if (kind !== "remove" && kind !== "access") return {};
    const folder = saved.computer.workspaces.find(
      (candidate) => candidate.workspaceId === workspaceId,
    );
    if (!folder || (kind === "access" && folder.access === "read")) continue;
    // Of a folder that was to go, the writing in it says nothing more.
    if (kind === "access" && stays.has(folder.workspaceId)) continue;
    stays.set(folder.workspaceId, {
      allowed: kind === "remove" ? "folder" : "writing",
      folder: folder.label,
    });
  }
  const [one, another] = [...stays.values()];
  return one && !another ? { accessStays: one } : {};
}

export class ProductConfigurationService {
  private readonly now: () => string;
  private readonly id: () => string;
  private readonly computerId: () => string | null;
  private readonly taskModelPolicy: TaskModelPolicyResolver | undefined;
  private readonly unanswered: () => readonly SettingsDocumentChange[];
  private link: SettingsLink | undefined;
  // The last document Go answered, replaced whole and never edited.
  private held: ProductSettings | null = null;
  private fault: ProductConfigurationSnapshot = settingsError(null);
  // What this core says of a reduction it saved over a withdrawal that failed.
  private accessHeld:
    | NonNullable<SettingsDocumentState["held"]>
    | typeof CHANGE_NOT_SAVED
    | undefined;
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
    this.computerId = dependencies.computerId ?? (() => null);
    this.taskModelPolicy = dependencies.taskModelPolicy;
    this.unanswered = dependencies.unanswered ?? (() => []);
  }

  // Trusted boot composition only, once the core runs.
  attachDocuments(link: SettingsLink, announced: () => void = () => {}): void {
    if (this.link) throw new Error("COMPUTER_AUTHORITY_ALREADY_BOUND");
    this.follow(link, announced);
  }

  // The link of a core started in place of a lost one. It waits for the turn,
  // so that a change under way ends on the link it was asked of, and from then
  // the old link shows nothing.
  replaceDocuments(
    link: SettingsLink,
    announced: () => void = () => {},
  ): Promise<void> {
    return this.exclusive(async () => this.follow(link, announced));
  }

  private follow(link: SettingsLink, announced: () => void): void {
    this.link = link;
    link.follow(
      (state) => {
        if (this.link === link) this.show(state);
      },
      () => {
        if (this.link === link) announced();
      },
    );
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
        : {
            status: "ready",
            settings: structuredClone(this.held),
            ...(this.accessHeld ? { accessHeld: this.accessHeld } : {}),
            ...(this.accessHeld === CHANGE_NOT_SAVED
              ? staysAllowed(this.held, this.unanswered())
              : {}),
          },
    );
  }

  /**
   * Shows what is saved behind every change under way; false where that cannot
   * be read now, and the snapshot may then predate one.
   */
  settled(): Promise<boolean> {
    return this.link?.settled() ?? Promise.resolve(false);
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

  async selectSecureMcpChatGptApp(input: unknown): Promise<MutationResult> {
    return this.ask("selectApp", input);
  }

  async recordSecureMcpChallenge(input: unknown): Promise<MutationResult> {
    return this.ask("prepareChallenge", input);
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

  // One command of Go's owner of the connector key, with what it answered
  // beside the settings. It takes the same turn as a change of the document.
  custody<Call extends keyof CustodyCalls>(
    call: Call,
    body: CustodyCalls[Call],
  ): Promise<
    Readonly<{ result: ProductConfigurationResult; answer: CustodyReply }>
  > {
    return this.exclusive(async () => {
      const answer: CustodyReply = this.link
        ? await this.link.custody(call, body)
        : { status: "refused", code: "SETTINGS_UNAVAILABLE" };
      return {
        result:
          answer.status === "done"
            ? { ok: true, snapshot: this.snapshot() }
            : {
                ok: false,
                error: custodyFailure(call, answer),
                snapshot: this.snapshot(),
              },
        answer,
      };
    });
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

  async recordCodexAgentVerification(input: unknown): Promise<MutationResult> {
    return this.ask("codexAgent", input);
  }

  async recordCodexAgentFailure(input: unknown): Promise<MutationResult> {
    return this.ask("codexAgentFailure", { failure: input });
  }

  async recordCodexHostFailure(
    input: unknown,
    version?: string | null,
  ): Promise<MutationResult> {
    return this.ask("codexHostFailure", {
      failure: input,
      ...(version ? { version } : {}),
    });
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
  private show(
    state: Pick<
      SettingsDocumentState,
      "document" | "error" | "held" | "withheld"
    >,
  ): void {
    // The other sentences ask for a restart, which does not end what is withheld.
    this.accessHeld = state.withheld ? CHANGE_NOT_SAVED : state.held;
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
  protected ask(
    kind: string,
    input: unknown,
    options: Readonly<{ revision?: number | undefined }> = {},
  ): Promise<MutationResult> {
    return this.exclusive(async () => {
      if (!this.link) return this.failure("SETTINGS_UNAVAILABLE");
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

  private result(reply: SettingsReply): MutationResult {
    return reply.status === "done"
      ? { ok: true, snapshot: this.snapshot() }
      : this.failure(failureOf(reply));
  }

  private failure(error: Refused): MutationResult {
    return { ok: false, error, snapshot: this.snapshot() };
  }
}
