# What still has to be witnessed for 0.6.0

Source tests and fixtures do not prove these. Each needs a real Mac and the signed, notarized release files. An unchecked item is not a receipt. Keep private evidence private.

- [ ] **Signed first start.** Farol installed by the command, and from a downloaded ZIP, opens. The shell and the tunnel work.
- [ ] **Keychain question.** At the first signed start over a 0.5.x profile, note whether macOS asks about the keychain, and what happens after **Deny**.
- [ ] **Sign-in survives.** After replacing 0.5.34 with 0.6.0 by hand, the ChatGPT sign-in, the settings and the connection are still there.
- [ ] **Folder and microphone permissions.** macOS asks at most once, and the permissions stay after an update to the next signed version.
- [ ] **Offline Gatekeeper.** A downloaded copy opens with no network.
- [ ] **Update.** One signed version updates to the next signed version, both on Quit and by **Restart and Update**.
- [ ] **No old copy left.** After the update there is one Farol on the Mac, and `installed-updates` of the production profile is gone a few minutes after a start.

[Signed package](modules/release/signed-package.md) · [Updating on Quit](modules/release/update.md) · [Technical references](README.md)
