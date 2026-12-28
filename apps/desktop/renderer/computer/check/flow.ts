// What outlives the check's page, per window: the separate tests already asked
// for and the automatic reads of a saved confirmation.
import type { Destination } from "../../contract/destination";
import type { RendererFacade } from "../../contract/facade";

const requestedSeparateTests = new WeakMap<RendererFacade, Set<string>>();
const automaticAttachmentReads = new WeakMap<
  RendererFacade,
  { binding: string; destination: Destination }
>();

export function separateTestAsked(
  facade: RendererFacade,
  binding: string,
): boolean {
  return requestedSeparateTests.get(facade)?.has(binding) === true;
}

export function markSeparateTest(
  facade: RendererFacade,
  binding: string,
): void {
  const requested = requestedSeparateTests.get(facade) ?? new Set<string>();
  requested.add(binding);
  requestedSeparateTests.set(facade, requested);
}

export function withdrawSeparateTest(
  facade: RendererFacade,
  binding: string,
): void {
  requestedSeparateTests.get(facade)?.delete(binding);
}

export function confirmationReadMade(
  facade: RendererFacade,
  binding: string,
  destination: Destination,
): boolean {
  const made = automaticAttachmentReads.get(facade);
  return made?.binding === binding && made.destination === destination;
}

export function noteConfirmationRead(
  facade: RendererFacade,
  binding: string,
  destination: Destination,
): void {
  automaticAttachmentReads.set(facade, { binding, destination });
}
