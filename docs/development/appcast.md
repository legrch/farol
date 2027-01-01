# Make and check an update feed

Start with the ZIP and `farol-release.json` from the
[signed package](../reference/modules/release/signed-package.md) archive step.
Use the directory that holds both files. The tool requires the pinned Developer
ID team, a notarized format 2 release and its signed package metadata. The feed
URL and key come from the packaged `Info.plist`, as Sparkle reads them, and the
build identity, manifest and release must name one build. The
archive producer owns the Apple signature and ticket checks. The feed commands
run offline with Node and the system Python 3 ZIP and plist readers.

Keep a single unencrypted Ed25519 PKCS#8 PEM file outside the release folder.
Use a regular file owned by the current user with mode `0600`. Supply its path
as `--key`. The corresponding public key is the base64 encoding of the 32 raw
bytes configured when [building with Sparkle](sparkle.md).

```sh
node tooling/appcast.mjs make --release=/absolute/release --previous=/absolute/previous.xml --key=/absolute/key.pem --out=/absolute/appcast.xml
node tooling/appcast.mjs check --release=/absolute/release --appcast=/absolute/appcast.xml --public-key="$PUBLIC_ED_KEY"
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

[Development](README.md)
