import type { ReadConversationTurn } from "./state";
import { plainText } from "./CurrentTurn";

export function PreviousTurns({
  history,
}: Readonly<{ history: readonly ReadConversationTurn[] }>) {
  return (
    <section aria-label="Previous turns">
      <h3>Previous turns</h3>
      {history.map((turn) => (
        <p className="notice" key={turn.view.handleId}>
          {plainText(turn.view.result?.text ?? turn.text)}
        </p>
      ))}
    </section>
  );
}
