import type { ReactNode } from "react";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { Command } from "../../command/controls/button";
import { GateNotice } from "../../kit/gate";
import { type Actions } from "../../command/dispatch/actions";
import type { CheckPage } from "./model";

/** The test's section: what the check says now, and what to do about it. */
export function VerifySection({
  page,
  facade,
  actions,
  message,
  told,
  probe,
  action,
  onRefresh,
  onReview,
  onPrepare,
}: {
  page: CheckPage;
  facade: RendererFacade;
  actions: Actions;
  /** What the last Ping of a finished Setup came to. */
  message: string;
  /** What the last read of the saved confirmation told. */
  told: string | null;
  /** The Ping's own button, where the page offers one. */
  probe: ReactNode;
  /** The test's button, where no footer of Setup holds it. */
  action: ReactNode;
  onRefresh(): void;
  onReview(): void;
  onPrepare(current: WindowSnapshot): boolean;
}) {
  const { gate, earlier, below } = page;
  return (
    <section className="setup-test" aria-label="Test in ChatGPT">
      <h3>{page.heading}</h3>
      {message && <p role="status">{message}</p>}
      <p className="description" id="setup-test-blocked">
        {page.hint}
      </p>
      <GateNotice
        facade={facade}
        failures={gate.failures}
        className="setup-result setup-gate-status"
        state={gate.state}
        awaiting={gate.awaiting}
      >
        <strong>{gate.heading}</strong>
        <p>{gate.sentence}</p>
        {gate.action && (
          <button
            type="button"
            className="text-button"
            disabled={gate.action.disabled}
            onClick={() => {
              const does = gate.action?.does;
              if (page.confirmation.waiting) onRefresh();
              else if (does?.kind === "refresh") void actions.refresh();
              else if (does?.kind === "keep")
                void actions.run({ kind: "computer.keep-settings" });
              else if (does?.kind === "chatgpt")
                facade.navigate({
                  area: "chatgpt",
                  taskId: "",
                  connectionCheckReturn: true,
                });
              else
                void actions.run({
                  kind: "onboarding.open-help",
                  destination: does?.destination ?? "setup-guide",
                });
            }}
          >
            {gate.action.label}
          </button>
        )}
        {told && (
          <p className="setup-confirmation-read" role="status">
            {told}
          </p>
        )}
      </GateNotice>
      {probe}
      {earlier && (
        <>
          <p className="description" id="setup-test-earlier">
            {earlier.sentence}
          </p>
          <button
            type="button"
            className="text-button"
            onClick={() =>
              facade.navigate({ area: "setup", setupStep: earlier.step })
            }
          >
            Open {earlier.name}
          </button>
        </>
      )}
      {below.kind === "passed" ? (
        <div className="setup-success" role="status">
          <strong>{below.heading}</strong>
          <p>
            ChatGPT used Farol, reached this Mac and verified {below.reached}.
            No file contents were read.
          </p>
        </div>
      ) : below.kind === "waiting" ? (
        <>
          <button
            type="button"
            className="text-button setup-review-connection"
            onClick={onReview}
          >
            Show connection details
          </button>
          <p className="description">
            Farol checks the saved confirmation automatically when you return
            here. Refresh status checks again without sending a message. The
            earlier test stays in Unresolved actions.
          </p>
        </>
      ) : below.kind === "prepare" ? (
        <>
          <p className="description">
            Prepare a fresh test for this app by refreshing this Mac’s
            connection. Your saved key and workspace settings stay in place.
          </p>
          <Command
            className="primary"
            actions={actions}
            command={{ kind: "connector.repair" }}
            disabled={below.disabled}
            admit={onPrepare}
          >
            Prepare new test
          </Command>
        </>
      ) : (
        <>
          {below.note && <p className="description">{below.note}</p>}
          {action}
        </>
      )}
      {page.repair && (
        <p className="description" role="alert">
          {page.repair}
        </p>
      )}
      {page.starting && (
        <Command actions={actions} command={{ kind: "connector.stop" }}>
          Cancel
        </Command>
      )}
    </section>
  );
}
