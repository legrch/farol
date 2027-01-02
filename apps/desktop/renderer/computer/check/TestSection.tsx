import type { ReactNode } from "react";
import { Command } from "../../command/controls/Command";
import { type Actions } from "../../command/dispatch/actions";
import { GateNotice } from "../../kit/GateNotice";
import type { RendererFacade } from "../../contract/facade";
import type { CheckPage } from "./model";

/** The test's section: its state, what holds it, and what it came to. */
export function TestSection({
  page,
  facade,
  actions,
  message,
  action,
}: {
  page: CheckPage;
  facade: RendererFacade;
  actions: Actions;
  /** What the last test of this window came to. */
  message: string;
  /** The test's button, where no footer of Setup holds it. */
  action: ReactNode;
}) {
  const { gate, earlier, passed } = page;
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
      >
        <strong>{gate.heading}</strong>
        <p>{gate.sentence}</p>
        {gate.action && (
          <button
            type="button"
            className="text-button"
            onClick={() => {
              const does = gate.action!;
              if (does.kind === "refresh") void actions.refresh();
              else if (does.kind === "keep")
                void actions.run({ kind: "computer.keep-settings" });
              else if (does.kind === "chatgpt")
                facade.navigate({
                  area: "chatgpt",
                  taskId: "",
                  connectionCheckReturn: true,
                });
              else
                void actions.run({
                  kind: "onboarding.open-help",
                  destination: does.destination ?? "setup-guide",
                });
            }}
          >
            {gate.action.label}
          </button>
        )}
      </GateNotice>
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
      {passed && (
        <div className="setup-success" role="status">
          <strong>{passed.heading}</strong>
          <p>ChatGPT used Farol and reached this Mac.</p>
        </div>
      )}
      {action}
      {page.starting && (
        <Command actions={actions} command={{ kind: "connector.stop" }}>
          Cancel
        </Command>
      )}
    </section>
  );
}
