import { useRef, useState } from "react";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { fencingIntents } from "../../command/admission/fences";
import { ActiveConversation } from "../conversation/active";
import { fenced, settings } from "../conversation/model";
import { unknownResult } from "../conversation/words";
import { AccountControls } from "./account";
import { approve } from "./approve";
import { discard } from "./discard";
import { inspect } from "./inspect";
import {
  accountIntention,
  boundPreview,
  discardIntention,
  previewEvidence,
  sendIntention,
  unresolvedPrepare,
  verifiedWorkspace,
} from "./model";
import { prepare, type Prepared } from "./prepare";
import { SelectedFile, type Preview } from "./preview";
import { send } from "./send";
import {
  approveSentence,
  discardSentence,
  inspectSentence,
  limitation,
  prepareSentence,
  sendSentence,
} from "./words";

export type ChatReadonlyProps = Readonly<{
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}>;

/** Safe metadata only. Every command belongs to an explicit user intention. */
export function ChatReadonly({ snapshot, facade }: ChatReadonlyProps) {
  const [workspaceId, setWorkspaceId] = useState("");
  const [message, setMessage] = useState("");
  const [pending, setPending] = useState(false);
  const [uncertain, setUncertain] = useState(false);
  const busy = useRef(false);
  const current = boundPreview(snapshot);
  const preview = current?.value;
  // The controller retains correlated receipts across component remounts. It
  // cannot recover an operation from a different window or backend lifetime.
  const visibleEvidence = snapshot.readPreview ?? previewEvidence(snapshot);
  const visiblePreview: Preview | null =
    visibleEvidence?.value.kind === "chatgpt.readonly-task-preview"
      ? visibleEvidence.value
      : null;
  const submission = visiblePreview
    ? snapshot.intents[sendIntention(visiblePreview.operationId)]
    : undefined;
  const retained = unresolvedPrepare(snapshot) || visiblePreview !== null;
  const outcomeUnknown =
    uncertain ||
    fencingIntents(snapshot).some((intent) => intent.state === "unknown");
  const paused = pending || uncertain || fenced(snapshot);
  const discardAttempted = Boolean(
    current && snapshot.intents[discardIntention(current)],
  );
  const blocked = retained && !pending && (!preview || discardAttempted);
  const accountAttempted = (action: "inspect" | "approve") =>
    Boolean(current && snapshot.intents[accountIntention(action, current)]);

  /** Holds the other actions only for what was really sent. */
  async function perform<Result extends Prepared>(
    doing: string,
    ask: (sending: () => void) => Promise<Result>,
    words: (outcome: Exclude<Result, { kind: "skipped" }>) => string | null,
  ) {
    if (busy.current || uncertain) return;
    let sent = false;
    try {
      const outcome = await ask(() => {
        sent = true;
        busy.current = true;
        setPending(true);
        setMessage(doing);
      });
      if (outcome.kind === "skipped") return;
      if (
        outcome.kind === "lost" ||
        (outcome.kind === "answered" && outcome.result.state === "unknown")
      )
        setUncertain(true);
      const sentence = words(outcome as Exclude<Result, { kind: "skipped" }>);
      if (sentence !== null) setMessage(sentence);
    } finally {
      if (sent) {
        busy.current = false;
        setPending(false);
      }
    }
  }
  const conversation = snapshot.readConversation;
  if (conversation && conversation.turns.length)
    return (
      <ActiveConversation
        conversation={conversation}
        snapshot={snapshot}
        facade={facade}
        held={{
          busy,
          pending,
          uncertain,
          message,
          setPending,
          setUncertain,
          setMessage,
        }}
      />
    );
  if (snapshot.directChatPreview) return null;
  return (
    <section className="settings-group" aria-label="Read-only file preview">
      <h2>Read-only file preview</h2>
      <p className="description">
        Choose a verified read-only folder, then select one text file in the
        system picker. Nothing is sent to ChatGPT until you review the file,
        confirm the account and choose Send.
      </p>
      <p className="description">
        You may see a file selected earlier. Check its path before continuing.
      </p>
      <div className="control-row">
        <label>
          Read-only folder{" "}
          <select
            value={workspaceId}
            disabled={paused || retained}
            onChange={(event) => setWorkspaceId(event.target.value)}
          >
            <option value="">Choose a verified folder…</option>
            {settings(snapshot)
              ?.computer.workspaces.filter((workspace) =>
                verifiedWorkspace(snapshot, workspace.workspaceId),
              )
              .map((workspace) => (
                <option
                  key={workspace.workspaceId}
                  value={workspace.workspaceId}
                >
                  {workspace.label} · {workspace.root}
                </option>
              ))}
          </select>
        </label>
        <button
          type="button"
          className="primary"
          disabled={
            paused || retained || !verifiedWorkspace(snapshot, workspaceId)
          }
          onClick={() =>
            void perform(
              "Choose a text file in the system picker…",
              (sending) => prepare(facade, workspaceId, sending),
              prepareSentence,
            )
          }
        >
          Choose file…
        </button>
      </div>
      {visiblePreview && (
        <SelectedFile
          preview={visiblePreview}
          revision={visibleEvidence?.revision}
        >
          <AccountControls
            preview={preview ?? null}
            submission={submission}
            paused={paused}
            inspectAttempted={accountAttempted("inspect")}
            approveAttempted={accountAttempted("approve")}
            onOpen={() => facade.navigate({ area: "chatgpt" })}
            onInspect={() =>
              void perform(
                "Reading the current ChatGPT account…",
                (sending) => inspect(facade, sending),
                inspectSentence,
              )
            }
            onApprove={() =>
              void perform(
                "Confirming this account…",
                (sending) => approve(facade, sending),
                approveSentence,
              )
            }
            onSend={() =>
              void perform("", (sending) => send(facade, sending), sendSentence)
            }
          />
        </SelectedFile>
      )}
      {paused && !outcomeUnknown && (
        <p role="status">
          Actions are paused while an action is in progress or the current state
          is unavailable.
        </p>
      )}
      {outcomeUnknown && <p role="status">{unknownResult}</p>}
      {blocked && <p role="alert">{limitation}</p>}
      {!outcomeUnknown && message && <p role="status">{message}</p>}
      {retained && (
        <div className="control-row">
          <button
            type="button"
            disabled={paused || !preview || discardAttempted}
            onClick={() =>
              void perform(
                "Discarding the exact preview…",
                (sending) => discard(facade, sending),
                discardSentence,
              )
            }
          >
            Discard preview
          </button>
        </div>
      )}
    </section>
  );
}
