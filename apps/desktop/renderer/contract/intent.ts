// One thing the owner asked for, and what became of it.
import type { ConnectorSetupReceipt } from "../../ipc/configuration/receipt";
import type { ProductConfigurationEvidence } from "../../ipc/configuration/contract";
import type {
  DiscardDecision,
  FolderGuideResult,
  ReadPreviewDecision,
} from "../../ipc/configuration/result";

type IntentOutcome = Readonly<{
  state: "pending" | "applied" | "refused" | "unknown";
  code: string | null;
  /** What the owner stopped or dismissed themselves: no failure. */
  cancelled?: true;
}>;

export type Intent = IntentOutcome &
  Readonly<{
    id: string;
    /** The exact preparation an answered submission belongs to. */
    readPreview?: ReadPreviewDecision & { prepareIntention: string };
    discard?: DiscardDecision;
    /** Current dispatcher promise only; not a settlement or authority receipt. */
    inFlight?: true;
    /** A later read showed what an unconfirmed settings write left. */
    savedValueRead?: true;
    /** Retained even when the guide reply never reached this window. */
    guideOperationId?: string;
    /** A passing setup step can prove a check, never a requested change. */
    guideCheckOnly?: boolean;
    /** The answer to this folder operation, even if a newer read won. */
    guide?: FolderGuideResult;
    /** The saved list limit in this Add refusal, even if a newer read won. */
    addLimit?: number;
    /** The folder Go named in this Add and the settings it answered with. */
    addedFolder?: Readonly<{ workspaceId: string; revision: number }>;
    /** Classified observation after a settled read. The lost reply stays unknown. */
    observedGuide?: IntentOutcome;
    /** What a support export saved, whatever became of the settings since. */
    supportFile?: Readonly<{
      fileName: string;
      bytes: number;
      withoutCore?: true;
    }>;
    /** Original command progress, independent of ambient snapshot ordering. */
    connectorSetup?: ConnectorSetupReceipt;
    /** This explicit check's result, never a current-document or account grant. */
    chatGptReadiness?: Extract<
      ProductConfigurationEvidence,
      { kind: "chatgpt.readiness" }
    >;
    connectorAttempt?: Readonly<{
      method: "computer.connector.open";
      requestId: string;
      operationId: string;
      outcome: "known" | "unknown";
    }>;
    /** When a start refused for the number made lately is admitted again. */
    retryAtMillis?: string;
  }>;
