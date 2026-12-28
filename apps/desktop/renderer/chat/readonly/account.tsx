// The account of one preview: checked, confirmed, then the one Send.
import type { Intent } from "../../../../../src/ui/renderer/contract";
import { sendableAgain } from "./model";
import type { Preview } from "./preview";
import { busySentence } from "./words";

export function AccountControls({
  preview,
  submission,
  paused,
  inspectAttempted,
  approveAttempted,
  onOpen,
  onInspect,
  onApprove,
  onSend,
}: Readonly<{
  /** null where the shown preview cannot be acted on. */
  preview: Preview | null;
  submission: Intent | undefined;
  paused: boolean;
  inspectAttempted: boolean;
  approveAttempted: boolean;
  onOpen(): void;
  onInspect(): void;
  onApprove(): void;
  onSend(): void;
}>) {
  return (
    <div className="control-row">
      <button type="button" onClick={onOpen}>
        Open ChatGPT
      </button>
      {!preview?.account ? (
        <button
          type="button"
          disabled={paused || !preview || inspectAttempted}
          onClick={onInspect}
        >
          Inspect current account
        </button>
      ) : preview.account.state === "observed" ? (
        <button
          type="button"
          disabled={paused || !preview || approveAttempted}
          onClick={onApprove}
        >
          Use this account
        </button>
      ) : (
        <>
          <p role="status">
            {!submission
              ? "Account confirmed for this preview. Nothing has been sent."
              : submission.state === "pending"
                ? "Submission is pending. Do not send this preview again."
                : sendableAgain(submission)
                  ? busySentence
                  : "Submission was attempted. Check its result before continuing."}
          </p>
          {preview.sendAvailable && (
            <button
              type="button"
              className="primary"
              onClick={onSend}
              disabled={
                paused || Boolean(submission && !sendableAgain(submission))
              }
            >
              Send to ChatGPT
            </button>
          )}
          {!preview.sendAvailable && (
            <p className="description">
              Sending from this preview is unavailable for the current model
              route.
            </p>
          )}
        </>
      )}
    </div>
  );
}
