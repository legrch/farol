import cases from "../fixtures/release-signed-cases.json";
import { FAROL_BUNDLE_ID } from "../../src/modules/release/domain/github";

/** The table of a signed copy that Go reads too, with the identity filled in. */
export const signedCases = JSON.parse(
  JSON.stringify(cases)
    .replaceAll("<bundle>", FAROL_BUNDLE_ID)
    .replaceAll("<product>", "Farol"),
) as typeof cases;
