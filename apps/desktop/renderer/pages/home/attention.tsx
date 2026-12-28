// What needs its owner besides the card above.
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { taskDestination, type Attention } from "./rows";

export function NeedsAttention({
  attention,
  facade,
}: {
  attention: Attention;
  facade: RendererFacade;
}) {
  return (
    <section className="home-attention" aria-labelledby="home-attention-title">
      <h2 id="home-attention-title">Needs attention</h2>
      {attention.actionable.map((item) => (
        <button
          className="home-row"
          key={item.key}
          onClick={() => facade.overlay("unresolved-actions")}
        >
          <span className="home-row-label">
            {item.label}
            <small>{item.note}</small>
          </span>
          <span className="home-link">Review</span>
        </button>
      ))}
      {attention.signedOut && (
        <button
          className="home-row"
          onClick={() =>
            facade.navigate({ area: "setup", setupStep: "signin" })
          }
        >
          <span className="home-row-label">
            ChatGPT is signed out
            <small>Farol needs it for its tasks and checks.</small>
          </span>
          <span className="home-link">Sign in</span>
        </button>
      )}
      {attention.tasks.map((task) => (
        <button
          className="home-row"
          key={task.key}
          onClick={() =>
            facade.navigate(taskDestination(facade.getSnapshot(), task))
          }
        >
          <span className="home-row-label">
            {task.label}
            <small>{task.note}</small>
          </span>
          <span className="home-link">Review</span>
        </button>
      ))}
      {attention.refused.map((row) => (
        <button
          className="home-row"
          key={row.key}
          onClick={() => facade.navigate(row.destination)}
        >
          <span className="home-row-label">
            {row.title}
            <small>{row.note}</small>
          </span>
          <span className="home-link">Review</span>
        </button>
      ))}
    </section>
  );
}
