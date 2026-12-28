// The steps an entity takes in a configuration command. The window owns the
// one sequence that sends it; what a step says is the entity's.
import type {
  ProductConfigurationCommand,
  ProductConfigurationEvidence,
} from "../../../../src/pkg/product-settings/contract";
import type { ConfigurationOutcome } from "../command/outcome";
import type { Intent } from "../contract/intent";
import type { WindowSnapshot } from "../contract/snapshot";
import type { Change } from "./change";

export type Command<Kind extends ProductConfigurationCommand["kind"]> = Extract<
  ProductConfigurationCommand,
  { kind: Kind }
>;

/** A reply that can be trusted to be one: a success or a real refusal. */
export type Answered = Exclude<ConfigurationOutcome, { kind: "unconfirmed" }>;

/** What a step brings: a change, then the intent the command ends with there. */
export type Step = Readonly<{
  change?: Change | null;
  ends?: Intent | null;
}> | null;

/** The reply to a command, as a step finds it. */
export type Answer = Readonly<{
  /** The window as the command was sent from it, and as it is at this step. */
  before: WindowSnapshot;
  now: WindowSnapshot;
  outcome: Answered;
  /** What a success brought with it. */
  evidence: ProductConfigurationEvidence | undefined;
  /** The settings revision it belongs to; null where a later read has won. */
  revision: number | null;
  /** No later request of the settings has begun. */
  latest: boolean;
}>;

export type Steps = Readonly<{
  /** The command is not sent as the others are: this answers it. */
  instead?: () => Promise<Intent>;
  /** The second key that holds a setup operation. */
  operationId?: string;
  /** The pending starts, by intention, that the command overtakes. */
  overtakes?: readonly string[];
  /** Under the latch, before the command is sent. */
  prepare?: (now: WindowSnapshot) => Step;
  /** The reply does not answer this command: nothing of it is adopted. */
  confirm?: (answer: Answer) => Intent | null;
  /** The settings of the reply were adopted, its evidence not yet. */
  deliver?: (answer: Answer) => Change | null;
  /** What a success leaves in the window. */
  adopt?: (answer: Answer) => Step;
  /** What the command's intent says of the evidence of a success. */
  carries?: (evidence: ProductConfigurationEvidence) => Partial<Intent>;
  /** The result is known, and not published yet. */
  settle?: (answer: Answer, result: Intent) => Step;
  /** The result was published and given. */
  answered?: (result: Intent, now: WindowSnapshot) => Change | null;
}>;

/** Called as the command is asked for, before its latch: also for a repeated one. */
export type Begin<Asked> = (
  command: Asked,
  intention: string,
  asked: WindowSnapshot,
) => Steps;
