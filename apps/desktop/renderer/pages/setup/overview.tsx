import { useState } from "react";
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import type { SetupPage } from "./model";
import type { SetupSection } from "./sections";

// The overview's guide link. A refusal is said until the section goes.
function SetupGuide({ facade }: { facade: RendererFacade }) {
  const [refused, setRefused] = useState(false);
  return (
    <>
      <button
        type="button"
        className="text-button"
        onClick={() => {
          setRefused(false);
          void facade
            .configure(
              { kind: "onboarding.open-help", destination: "setup-guide" },
              "setup:guide",
            )
            .then((result) => setRefused(result.state === "refused"));
        }}
      >
        Read the setup guide
      </button>
      {refused && (
        <p role="alert">
          Farol could not open the setup guide in your browser.
        </p>
      )}
    </>
  );
}

/** The welcome page: how far setup is, and the way into each step. */
export function SetupOverview({
  overview,
  facade,
  onNavigate,
}: {
  overview: NonNullable<SetupPage["overview"]>;
  facade: RendererFacade;
  onNavigate: (step: SetupSection) => void;
}) {
  const { start } = overview;
  return (
    <section className="setup-welcome" aria-label="Setup overview">
      <div className="setup-overview-summary" role="status">
        <strong>{overview.heading}</strong>
        <p className="description">{overview.summary}</p>
      </div>
      <ol>
        {overview.rows.map((row, index) => (
          <li key={row.step} data-check-state={row.state}>
            <button
              type="button"
              className="setup-overview-step"
              aria-label={row.label}
              aria-describedby={`setup-overview-${row.step}-state setup-overview-${row.step}-status`}
              onClick={() => onNavigate(row.step)}
            >
              <span className="setup-overview-marker" aria-hidden="true">
                {row.state === "verified" ? "✓" : index + 1}
              </span>
              <span className="setup-overview-copy">
                <strong>{row.label}</strong>
                <span
                  className="description"
                  id={`setup-overview-${row.step}-status`}
                >
                  {row.said}
                </span>
              </span>
              <span
                className="setup-overview-state"
                id={`setup-overview-${row.step}-state`}
              >
                {row.offers}
              </span>
            </button>
          </li>
        ))}
      </ol>
      {start && (
        <button
          type="button"
          className="primary"
          onClick={() => onNavigate(start.step)}
        >
          {start.label}
        </button>
      )}
      <SetupGuide facade={facade} />
    </section>
  );
}
