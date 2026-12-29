import type { SubmissionPhase } from "./task";
import type { BestEffortProfileResult } from "../profile/ping";
import type { VisibleOutputItem } from "../output";

// What the caller of a turn is told while it runs, and what it is asked.

type ChatGptTaskTextDelta = Readonly<{
  sequence: number;
  delta: string;
  text: string;
  observedCharacters: number;
}>;

export type ChatGptTaskObserver = Readonly<{
  onTextDelta?: (delta: ChatGptTaskTextDelta) => void | Promise<void>;
  // A source adapter chooses either legacy text deltas or semantic items for
  // one turn, never both. Items describe visible output, not tool execution.
  onVisibleItem?: (item: VisibleOutputItem) => void | Promise<void>;
  onDispatchIntent?: () => void | Promise<void>;
  // Explicit Go-owned check: one activation attempt, exact prepared text fence.
  // This flag is supplied only by trusted Main, never a page or renderer.
  connectionCheck?: boolean;
  // What the explicit check did at each best-effort preparation step, once,
  // before it types. Only the connection check receives this.
  onProfileSteps?: (steps: BestEffortProfileResult["steps"]) => void;
  onSendDispatched?: () => void;
  onSendAcknowledged?: () => void | Promise<void>;
  // Synchronous owner fence after the final awaited page verification.
  beforeSend?: () => boolean;
  manualDeepTest?: boolean;
  // Manual diagnostics end at the original click acknowledgement. This is not
  // evidence that the provider accepted the turn or completed a test.
  manualSubmissionOnly?: boolean;
  // A Full check needs the click phase even if the script throws.
  onCheckPhase?: (phase: SubmissionPhase) => void;
  // Only an app-bound connector check may finish from its exact
  // local receipt. This proves the connector effect, never a model answer.
  readConnectorReceipt?: () => Promise<boolean>;
  // Content-free elapsed times for the one app-bound check; diagnostic only.
  onConnectorTiming?: (
    event: Readonly<{
      stage:
        | "started"
        | "profile_ready"
        | "send_requested"
        | "send_acknowledged"
        | "receipt_confirmed"
        | "finished";
      elapsedMs: number;
    }>,
  ) => void;
  onCorrelation?: (
    correlation: Readonly<{
      turnUserId: string;
      turnAssistantId: string | null;
    }>,
  ) => void | Promise<void>;
}>;
