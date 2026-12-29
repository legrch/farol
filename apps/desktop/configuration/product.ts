import { AsyncLocalStorage } from "node:async_hooks";
import { settingsError } from "./settings/rules";
import {
  ProductConfigurationResultSchema,
  ProductConfigurationSnapshotSchema,
  ProductSettingsSchema,
  type ProductConfigurationResult,
  type ProductConfigurationSnapshot,
  type ProductSettings,
} from "../ipc/configuration/contract";
import type {
  CustodyCalls,
  CustodyReply,
  SettingsDocuments,
  SettingsReply,
} from "../bridge/computer/settings";
import type {
  SettingsDocumentChange,
  SettingsDocumentState,
} from "../bridge/wire";
import { notSaved, unrecordedEffect } from "../connector/unrecorded";
import type {
  TaskModelPolicyResolution,
  TaskModelPolicyResolver,
} from "../bridge/task/policy";
import type { TaskSelectionRequest } from "../bridge/task/settings";
import type {
  MutationResult,
  ProductSettingsStoreOptions,
  SetupSignIn,
  ProductConfigurationDependencies,
} from "./settings/input";
import { ProductSettingsStore } from "./settings/store";

export { ProductSettingsStore };
export type { ProductSettingsStoreOptions, ProductConfigurationDependencies };

// The desktop's view of the settings document. Go is its only writer and the
// only judge of it: each method here asks for one change and shows the answer.
// Nothing is written, repaired or decided by this process. A change of the
// Computer's authority is none of these: it is asked in configuration/computer/authority.

/** What the service asks of the core; see bridge/computer/settings. */
export type SettingsLink = Pick<
  SettingsDocuments,
  "change" | "follow" | "custody" | "settled" | "refresh"
>;

/** What the file held when this process read it, before its engine ran. */
export type LaunchState =
  | Readonly<{ kind: "absent" }>
  | Readonly<{ kind: "saved"; settings: ProductSettings }>
  | Readonly<{ kind: "fault"; code: SnapshotFault }>;
type SnapshotFault = Extract<
  ProductConfigurationSnapshot,
  { status: "error" }
>["error"];

type Refused = Extract<MutationResult, { ok: false }>["error"];
type CustodyRefused = Extract<
  ProductConfigurationResult,
  { ok: false }
>["error"];

/** What a command of the key's owner came to, with what Go answered. */
export type CustodyAnswered = Readonly<{
  result: ProductConfigurationResult;
  answer: CustodyReply;
}>;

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
  begin: "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE",
  claim: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
  clear: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
  attach: "SETTINGS_WRITE_FAILED",
  confirm: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
  settle: "SETTINGS_WRITE_FAILED",
} as const satisfies Record<keyof CustodyCalls, CustodyRefused>;

// A code of the key's owner that the renderer knows. A check that is confirmed
// was sent, so it is never refused.
function custodyFailure(
  call: keyof CustodyCalls,
  reply: CustodyReply,
): CustodyRefused {
  const known =
    ProductConfigurationResultSchema.options[1].shape.error.safeParse(
      reply.code,
    ).data;
  if (reply.status === "refused" && call !== "confirm")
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
  private readonly taskModelPolicy: TaskModelPolicyResolver | undefined;
  private readonly unanswered: () => readonly SettingsDocumentChange[];
  private link: SettingsLink | undefined;
  // The last document Go answered, replaced whole and never edited.
  private held: ProductSettings | null = null;
  private fault = settingsError(null);
  private read: LaunchState = { kind: "fault", code: this.fault.error };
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
  // repairing or migrating anything. Where there is none, Go says whether this
  // is a first run, whose document it makes, or a lost one.
  async initialize(): Promise<void> {
    if (this.link) return;
    let saved: ProductSettings | null = null;
    try {
      saved = await this.store.loadExisting();
    } catch (error) {
      this.held = null;
      this.fault = settingsError(error);
      this.read = { kind: "fault", code: this.fault.error };
      return;
    }
    this.held = saved;
    this.fault = settingsError(new Error("SETTINGS_NOT_FOUND"));
    this.read = saved ? { kind: "saved", settings: saved } : { kind: "absent" };
  }

  /** What `initialize` found; it does not follow what Go shows later. */
  launch(): LaunchState {
    return this.read;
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

  /** Shows what Go wrote while it answered a call of another of its owners. */
  refresh(): Promise<void> {
    return this.link?.refresh() ?? Promise.resolve();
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

  async recordChatGptObservation(
    input: unknown,
    preserveOutcomeUnknown = false,
  ): Promise<MutationResult> {
    return this.ask("observeChatGpt", {
      observation: input,
      preserve: preserveOutcomeUnknown,
    });
  }

  // One command of Go's owner of the connector key, with what it answered
  // beside the settings. It takes the same turn as a change of the document.
  custody<Call extends Exclude<keyof CustodyCalls, "confirm">>(
    call: Call,
    body: CustodyCalls[Call],
  ): Promise<CustodyAnswered> {
    return this.exclusive(() => this.askCustody(call, body));
  }

  // Ends a check whose one Send was claimed: Go waits for its proof and records
  // it. It takes no turn, for the wait is long and a change of the settings, which
  // it would hold up, has to end it.
  confirm(body: CustodyCalls["confirm"]): Promise<CustodyAnswered> {
    return this.askCustody("confirm", body);
  }

  private async askCustody<Call extends keyof CustodyCalls>(
    call: Call,
    body: CustodyCalls[Call],
  ): Promise<CustodyAnswered> {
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

  async markSetupVisited(step: unknown): Promise<MutationResult> {
    return this.ask("visitStep", { step });
  }

  // Go decides whether setup may be finished. `signIn` is asked in this turn, for
  // what the page shows as the change is sent; what cannot be read is not seen.
  async setSetupJourney(
    input: unknown,
    signIn: () => SetupSignIn | null = () => null,
  ): Promise<MutationResult> {
    return this.exclusive(async () => {
      let seen: SetupSignIn | null;
      try {
        seen = signIn();
      } catch {
        seen = null;
      }
      return this.ask("journey", { ...members(input), signIn: seen });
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
  protected ask(kind: string, input: unknown): Promise<MutationResult> {
    return this.exclusive(async () => {
      if (!this.link) return this.failure("SETTINGS_UNAVAILABLE");
      return this.result(
        await this.link.change(
          kind,
          this.now(),
          JSON.stringify(input) ?? "null",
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
