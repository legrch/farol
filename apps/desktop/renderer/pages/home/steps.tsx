// The steps of an unfinished setup.
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import type { Steps } from "./model";

export function SetupSteps({
  steps,
  facade,
}: {
  steps: Steps;
  facade: RendererFacade;
}) {
  return (
    <section className="home-setup-card" aria-labelledby="home-setup-title">
      <h2 id="home-setup-title">Finish setup</h2>
      <p>Complete these four steps to connect ChatGPT to this Mac.</p>
      <ol className="home-setup-steps">
        {steps.entries.map((entry) => (
          <li
            key={entry.step}
            data-state={entry.state}
            aria-current={entry.current ? "step" : undefined}
          >
            <span className="home-step-number" aria-hidden="true">
              {entry.mark}
            </span>
            <span>
              {entry.label}
              <small>{entry.note}</small>
            </span>
          </li>
        ))}
      </ol>
      <button
        className="primary"
        onClick={() =>
          facade.navigate({ area: "setup", setupStep: steps.next })
        }
      >
        Continue setup
      </button>
    </section>
  );
}
