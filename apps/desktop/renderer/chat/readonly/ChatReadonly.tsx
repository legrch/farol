import { useState } from "react";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { usePending } from "../pending";
import { ActiveConversation } from "../conversation/ActiveConversation";
import { settings } from "../conversation/model";
import { unknownResult } from "../conversation/words";
import { AccountControls } from "./AccountControls";
import { approve } from "./approve";
import { discard } from "./discard";
import { inspect } from "./inspect";
import { previewControls, verifiedWorkspace } from "./model";
import { prepare } from "./prepare";
import { SelectedFile } from "./SelectedFile";
import { send } from "./send";
import {
  approveSentence,
  discardSentence,
  inspectSentence,
  limitation,
  prepareSentence,
  sendSentence,
} from "./words";

type ChatReadonlyProps = Readonly<{
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}>;

/** Safe metadata only. Every command belongs to an explicit user intention. */
export function ChatReadonly({ snapshot, facade }: ChatReadonlyProps) {
  const [workspaceId, setWorkspaceId] = useState("");
  const actions = usePending(snapshot, "readonly");
  const { pending, paused, outcomeUnknown, message, perform } = actions;
  const {
    preview,
    visiblePreview,
    revision,
    submission,
    retained,
    discardAttempted,
    discarding,
    replaced,
    inspectAttempted,
    approveAttempted,
  } = previewControls(snapshot);
  const blocked = retained && !pending && (!preview || discardAttempted);

  const conversation = snapshot.readConversation;
  if (conversation && conversation.turns.length)
    return (
      <ActiveConversation
        conversation={conversation}
        snapshot={snapshot}
        facade={facade}
        actions={actions}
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
              (sending) => prepare(facade, workspaceId, sending),
              prepareSentence,
              "Choose a text file in the system picker…",
            )
          }
        >
          Choose file…
        </button>
      </div>
      {visiblePreview && (
        <SelectedFile preview={visiblePreview} revision={revision}>
          <AccountControls
            preview={preview ?? null}
            submission={submission}
            paused={paused || discarding || replaced}
            replaced={replaced}
            discarding={discarding}
            inspectAttempted={inspectAttempted}
            approveAttempted={approveAttempted}
            onOpen={() => facade.navigate({ area: "chatgpt" })}
            onInspect={() =>
              void perform(
                (sending) => inspect(facade, sending),
                inspectSentence,
                "Reading the current ChatGPT account…",
              )
            }
            onApprove={() =>
              void perform(
                (sending) => approve(facade, sending),
                approveSentence,
                "Confirming this account…",
              )
            }
            onSend={() =>
              void perform((sending) => send(facade, sending), sendSentence, "")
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
                (sending) => discard(facade, sending),
                discardSentence,
                "Discarding the exact preview…",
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
