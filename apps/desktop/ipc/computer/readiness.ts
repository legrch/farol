import type { ProductSettings } from "../configuration/contract";

// The app test asks only for the saved sign-in check. Finishing setup also
// needs the live page observation and the engine's sign-in step.
export function savedSignIn(
  settings: ProductSettings,
  buildId: string,
): boolean {
  const page = settings.setup.chatgpt;
  return !page.outcomeUnknown && page.verified?.buildId === buildId;
}
