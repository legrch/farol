import { allowedChatGptPageUrl } from "../policy";

type ManualTargetContents = Readonly<{
  id: number;
  getURL: () => string;
  isDestroyed: () => boolean;
}>;

type ManualTargetSurface = Readonly<{
  webContents: ManualTargetContents;
  isDestroyed: () => boolean;
}>;

type ManualTargetPorts<Surface extends ManualTargetSurface> = Readonly<{
  surface: () => Surface | null;
  loaded: () => boolean;
  documentGeneration: () => number;
  e2eOrigin: () => string | null;
}>;

export type ManualTargets = Readonly<{
  // Pins the exact existing document; the closure rechecks every fact live.
  captureTarget: () => (() => boolean) | null;
}>;

export function createManualTargets<Surface extends ManualTargetSurface>(
  ports: ManualTargetPorts<Surface>,
): ManualTargets {
  const captureTarget = (): (() => boolean) | null => {
    const surface = ports.surface();
    if (
      !surface ||
      surface.isDestroyed() ||
      surface.webContents.isDestroyed() ||
      !ports.loaded()
    )
      return null;
    const url = surface.webContents.getURL();
    if (!allowedChatGptPageUrl(url, ports.e2eOrigin())) return null;
    const generation = ports.documentGeneration();
    return () =>
      ports.surface() === surface &&
      !surface.isDestroyed() &&
      !surface.webContents.isDestroyed() &&
      ports.loaded() &&
      ports.documentGeneration() === generation &&
      surface.webContents.getURL() === url;
  };
  return { captureTarget };
}
