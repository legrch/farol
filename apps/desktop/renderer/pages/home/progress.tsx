// What Farol is doing now about the connection, and that it takes long.
import { useEffect, useState } from "react";
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import type { Progress } from "./model";

export function ConnectionProgress({
  progress,
  facade,
}: {
  progress: Progress;
  facade: RendererFacade;
}) {
  const { title, detail, slowDetail, action, waits } = progress;
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    if (waits) return;
    const timer = setTimeout(() => setSlow(true), 30_000);
    return () => clearTimeout(timer);
  }, [waits]);
  const displayedTitle = slow ? "Taking longer than expected" : title;
  return (
    <section
      className="home-status-card home-connection-progress"
      role="status"
      aria-live="polite"
      aria-busy="true"
      aria-label={displayedTitle}
    >
      <span className="home-progress-spinner" aria-hidden="true" />
      <div>
        <h2>{displayedTitle}</h2>
        <p>{slow ? slowDetail : detail}</p>
      </div>
      {action === "view" ? (
        <button
          onClick={() => facade.navigate({ area: "chatgpt", taskId: "" })}
        >
          View check
        </button>
      ) : action === "checking" ? (
        <button disabled>Checking…</button>
      ) : null}
    </section>
  );
}
