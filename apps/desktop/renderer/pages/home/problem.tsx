// The one thing that needs its owner, with the way to it.
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import type { Problem } from "./kinds";

export function ProblemCard({
  problem,
  connecting,
  onConnect,
  facade,
}: {
  problem: Problem;
  connecting: boolean;
  onConnect: () => void;
  facade: RendererFacade;
}) {
  return (
    <section
      className="home-status-card home-health-warning"
      aria-label={problem.label}
      role="status"
    >
      <div>
        <h2>{problem.title}</h2>
        <p>
          {problem.detail}
          {problem.cause}
        </p>
      </div>
      <button
        className={problem.action === "connect" ? "primary" : undefined}
        disabled={problem.action === "connect" && connecting}
        onClick={() => {
          const { action } = problem;
          if (action === "connect") onConnect();
          else if (action === "refresh") void facade.refresh();
          else facade.navigate({ area: "setup", setupStep: action });
        }}
      >
        {problem.button}
      </button>
    </section>
  );
}
