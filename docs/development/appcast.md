# Make and check an update feed

Start with the ZIP and `farol-release.json` from the
[signed package](../reference/modules/release/signed-package.md) archive step.
Use the directory that holds both files. The tool requires the pinned Developer
ID team, a notarized format 2 release and its signed package metadata. The feed
URL and key come from the packaged `Info.plist`, as Sparkle reads them, and the
build identity, manifest and release must name one build. `make` refuses a
package whose key or feed URL differs from the ones pinned in
`tooling/signing-policy.mjs`, before it asks for the private key. The
archive producer owns the Apple signature and ticket checks. The feed commands
run offline with Node and the system Python 3 ZIP and plist readers.

`make` takes the private key from `--key` in one of two forms.

- `--key=keychain` reads the generic password with service
  `https://sparkle-project.org` and account `farol` from the login keychain.
  Its value is the base64 of the 32-byte Ed25519 seed, as Sparkle stores it.
  macOS may ask the owner to allow the read, and the tool waits up to 120
  seconds. The real key stays in the keychain: do not export it to a file.
- `--key=/absolute/key.pem` reads a single unencrypted Ed25519 PKCS#8 PEM file.
  Keep it outside the release folder, as a regular file owned by the current
  user with mode `0600`.

The tool reads the key only after the release, the previous feed, the versions
and the output path pass. The corresponding public key is the base64 encoding of
the 32 raw bytes configured when [building with Sparkle](sparkle.md), and it
must match the one in the packaged app.

Write the feed into the release directory. A signed release has four files:
the ZIP, `farol-release.json`, `SHA256SUMS` and `appcast.xml`. Run
`node tooling/verify-release-assets.mjs /absolute/release` after `make`.

```sh
node tooling/appcast.mjs make --release=/absolute/release --previous=/absolute/previous.xml --key=keychain --out=/absolute/release/appcast.xml
node tooling/appcast.mjs check --release=/absolute/release --appcast=/absolute/release/appcast.xml --public-key="$PUBLIC_ED_KEY"
```

Use `--previous=none` only for the first feed. For every later release, supply
the latest accepted feed. The local tool relies on the operator for that
history. It verifies the previous feed with the same public key. Both the
three-part stable version and the build number must advance independently
past the previous offer and the last unsigned release. The launcher accepts
numeric versions only.

`make` signs the ZIP and the single-item feed, checks the result and creates
a new file exclusively. `check` verifies the canonical XML and both signatures
against the supplied key and release bytes. It can run with just the public
key. Both commands print the version, build and packaged `updates.feedUrl` as
JSON. Compare that URL with the intended destination. The enclosure always
points to the versioned GitHub release ZIP. Publishing is a separate step.

## Where the feed lives

Installed copies read
`https://github.com/legrch/farol/releases/latest/download/appcast.xml`.
So every signed release carries its `appcast.xml` as an asset. A Latest release
without it leaves installed copies unable to check. Take the previous feed from
that address; the first one, for 0.6.0, has `--previous=none`.

[Development](README.md)
