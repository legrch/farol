import type { RendererFacade } from "../../contract/facade";
import { submit } from "../submit";
import { fenced, type Outcome } from "../conversation/model";
import { accountIntention, boundPreview } from "./model";

/** Reads once which account is open, for the bound preview. */
export async function inspect(
  facade: RendererFacade,
  sending: () => void,
): Promise<Outcome> {
  const state = facade.getSnapshot();
  const exact = boundPreview(state);
  if (fenced(state) || !exact || exact.value.account)
    return { kind: "skipped" };
  const intention = accountIntention("inspect", exact);
  if (state.intents[intention]) return { kind: "skipped" };
  sending();
  return submit(() =>
    facade.configure(
      {
        kind: "chatgpt.inspect-readonly-account",
        operationId: exact.value.operationId,
      },
      intention,
    ),
  );
}
