import type { WebContents } from "electron";
import type { ChatGptRouteOptions } from "../options";
import type { ChatGptRouteSurface } from "./surface";

/**
 * The route's window and document, as every part of the route reads them. Each
 * member asks the route at the moment it is called: a window may be replaced
 * and a document may move across any await.
 */
export type LiveRoute = Readonly<{
  options: ChatGptRouteOptions;
  surface: () => ChatGptRouteSurface | null;
  // These contents are the route's own live window, and it is not closing.
  owns: (contents: WebContents) => boolean;
  loaded: () => boolean;
  // The load of the current document ended in an error.
  loadFailed: () => boolean;
  // A full navigation has begun and nothing has committed yet.
  awaitingCommit: () => boolean;
  // Advances with every document and every address of one.
  documentGeneration: () => number;
  // Advances with documents alone: a conversation the page creates in place is
  // no new one.
  physicalGeneration: () => number;
  disposing: () => boolean;
}>;
