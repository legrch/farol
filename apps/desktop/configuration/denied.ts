import type { ApprovedProductWorkspace } from "../../../src/pkg/product-settings/contract";

// Which of the workspace's paths are denied.
//
// S35-TA-4: this used to sit inline in `main.ts`, which exports nothing and
// which no test loads, so its call sites were unpinnable by construction.
// The adapters underneath are thoroughly tested — but they are tested against
// descriptors the tests build themselves, so a composition that handed them
// the wrong denied list would not have failed anything.
// Same reason the registry's durable writes were moved out: a replica in a test
// proves only that the replica is right.

/**
 * The workspace's exclusions as the root-relative prefixes the descriptor
 * carries.
 *
 * An exclusion that is not below `<root>/` is carried by nothing, which is
 * correct for a path outside the workspace and would have been fail-OPEN for
 * one naming the root itself: settings saying "exclude everything" reading as
 * "exclude nothing". `ApprovedProductWorkspaceSchema` used to exempt
 * `excluded === workspace.root` from "exclusion escapes root"; S35-TA-4
 * removed that exemption, so the one shape this function cannot express is
 * now invalid settings and never reaches it.
 */
export function workspaceDeniedPaths(
  workspace: ApprovedProductWorkspace,
): readonly string[] {
  const prefix = workspace.root === "/" ? "/" : `${workspace.root}/`;
  return workspace.excludedPaths.flatMap((excluded) =>
    excluded.startsWith(prefix) ? [excluded.slice(prefix.length)] : [],
  );
}
