import { describe, expect, expectTypeOf, it } from "vitest";
import type * as controller from "../app/installed";
import type { RetainedReleaseManifest } from "../domain/github";
import type * as domain from "../domain/installed";
import * as contract from "./updater";

// Writes a shape out field by field: an intersection compares as its fields, and
// a method as its arguments and result, so a widened parameter does not pass.
type Spelled<T> = T extends (...args: infer A) => infer R
  ? [Spelled<A>, Spelled<R>]
  : T extends Promise<infer V>
    ? Promise<Spelled<V>>
    : T extends object
      ? { [K in keyof T]: Spelled<T[K]> }
      : T;

// The type checker is the test: a field changed on one side fails typecheck.
describe("installed updater contract", () => {
  it("is the port surface of the controller it replaces", () => {
    // Go decides over what a search found and names the build it downloads.
    type Decided = "discover" | "download";
    expectTypeOf<
      Spelled<Omit<contract.InstalledUpdaterPorts, Decided>>
    >().toEqualTypeOf<
      Spelled<Omit<controller.InstalledUpdaterPorts, Decided>>
    >();
    expectTypeOf<Spelled<contract.ReadyUpdate>>().toEqualTypeOf<
      Spelled<controller.ReadyUpdate>
    >();
    expectTypeOf<Spelled<contract.UpdateHandoff>>().toEqualTypeOf<
      Spelled<controller.UpdateHandoff>
    >();
    expectTypeOf<Spelled<contract.ConfirmedUpdateRestart>>().toEqualTypeOf<
      Spelled<controller.ConfirmedUpdateRestart>
    >();
    expectTypeOf<Spelled<contract.UpdateView>>().toEqualTypeOf<
      Spelled<controller.UpdateView>
    >();
  });

  it("repeats the domain's shapes", () => {
    expectTypeOf<Spelled<contract.UpdateNotice>>().toEqualTypeOf<
      Spelled<domain.UpdateNotice>
    >();
    expectTypeOf<Spelled<contract.UpdateDownloadProgress>>().toEqualTypeOf<
      Spelled<domain.UpdateDownloadProgress>
    >();
    expectTypeOf<Spelled<contract.AutomaticUpdatePreference>>().toEqualTypeOf<
      Spelled<domain.AutomaticUpdatePreference>
    >();
    expectTypeOf<
      Spelled<contract.AutomaticUpdatePreferenceResult>
    >().toEqualTypeOf<Spelled<domain.AutomaticUpdatePreferenceResult>>();
    expectTypeOf<Spelled<contract.InstallOnQuitPreference>>().toEqualTypeOf<
      Spelled<domain.InstallOnQuitPreference>
    >();
    expectTypeOf<
      Spelled<contract.InstallOnQuitPreferenceResult>
    >().toEqualTypeOf<Spelled<domain.InstallOnQuitPreferenceResult>>();
    expectTypeOf<Spelled<contract.NormalQuitApplyContext>>().toEqualTypeOf<
      Spelled<domain.NormalQuitApplyContext>
    >();
    expectTypeOf<Spelled<contract.RetainedUpdateManifest>>().toEqualTypeOf<
      Spelled<RetainedReleaseManifest>
    >();
  });

  it("states the interval at which readiness is observed", () => {
    expect(contract.UPDATE_IDLE_CHECK_MS).toBe(60_000);
  });
});
