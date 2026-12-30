// Refresh reads saved settings without replaying a folder change.
import type { RendererFacade } from "../../contract/facade";
import type { PageProps } from "./actions";

export async function refresh(
  facade: RendererFacade,
  setupStep: PageProps["setupStep"],
): Promise<void> {
  await facade.refresh();
  if (setupStep === "signin") facade.refreshSignInStatus?.();
}
