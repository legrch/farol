// Refresh reads saved settings without replaying a folder change.
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { Actions, PageProps } from "./actions";
import type { Receipts } from "../admission/permitted";

export type RefreshPage = Readonly<{
  facade: RendererFacade;
  feedback: Receipts;
  setupStep: PageProps["setupStep"];
  /** Whether the page left, or asked for a later read. */
  superseded(): boolean;
  allowed: Actions["allowed"];
  run: Actions["run"];
}>;

export async function refresh({
  facade,
  setupStep,
  allowed,
  run,
}: RefreshPage): Promise<Intent | null> {
  const destination = facade.getSnapshot().destination;
  await facade.refresh();
  if (setupStep === "signin") {
    facade.refreshSignInStatus?.();
  } else if (
    setupStep === "attachment" &&
    facade.getSnapshot().destination === destination &&
    allowed("connector.check-attachment")
  ) {
    // Read the existing Go receipt; this command never creates a
    // challenge or opens/sends a ChatGPT test.
    return run({ kind: "connector.check-attachment" });
  }
  return null;
}
