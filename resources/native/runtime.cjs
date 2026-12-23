"use strict";
// Farol starts no runtime child. This entry stays in the package because every
// installed Farol verifies its next version against an exact entry set that
// names it. Drop it only after a verifier that accepts its absence has shipped
// and been installed: docs/installed-update-helper.md, bridge rule.
process.exitCode = 1;
