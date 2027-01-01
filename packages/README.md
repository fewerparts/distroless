# Debian inputs

Run the commands below from the repository root with Go, Make, and `gpgv`.
The [family recipes](../images/) select 14 packages from Debian 13 main.
The [amd64](trixie/amd64.lock.toml) and [arm64](trixie/arm64.lock.toml) locks
record one [Debian Snapshot](https://snapshot.debian.org/) timestamp in UTC.
Each archive uses the most recent import at or before that timestamp.

## Reproduce and fetch

```sh
make check-locks
make fetch
make fetch OFFLINE=1
make fetch IMAGE=cc
```

`make check-locks` verifies the signed releases and their compressed package
indexes. It resolves the complete family again and compares the resulting TOML
byte for byte. `make fetch` includes this check, verifies the archives, reads their
control records, and checks that every selected path and generator input has a
match. It runs no maintainer scripts and writes no root filesystem.

`make fetch` downloads only the selected image's packages. `IMAGE=cc`
stages all four. Each platform's image label and inventory use the SHA-256
of the canonical TOML lock filtered to its own packages, including the same
authenticated snapshot metadata. Changes to compiler package entries never
enter the data-only image's lock.

Use `PLATFORM=linux/amd64` or `PLATFORM=linux/arm64` with either command to
download inputs for one target. The CLI always checks that both lockfiles
agree on the snapshot, signed releases, and architecture-independent packages.

Verified inputs live in `.cache/debian/sha256/<digest>`. Keep the entire
directory with the matching Git revision to replay a build without access
to Debian. The cache includes the original signed `InRelease` documents,
`Packages.xz` indexes, and exact `.deb` archives. Shared digests need one
copy. A cold checkout retrieves them from the locked snapshot. With
`OFFLINE=1` a missing object fails immediately. Stage Go modules or build
the CLI beforehand for a disconnected host.

All reads recheck sizes and hashes. If verification fails, investigate the
reported digest. To retry a damaged download, move the affected object out of
the cache and rerun the online command. Keep the reviewed lock intact.

## Update and review

```sh
make lock
git diff -- packages/trixie
make affected BASE=main
make check-family
```

The default is 00:00 UTC on the previous day to allow time for snapshot
imports. To choose a recent import, set `SNAPSHOT=YYYYMMDDThhmmssZ`.
Updates require fresh metadata and resolve both architectures before writing
either lock. Use `make check-locks` for historical replay.

The CLI reports added, removed, upgraded, and downgraded packages, changes
to source versions, origins, digests, and dependencies, and the affected images.
Review changes to the package set, origins, downgrades, and replacements at
the same version especially carefully. Commit the two generated files together.

Only explicitly selected packages enter the lock. The recipe also records
the exact Debian `Depends` and `Pre-Depends` fields for review. For example,
`tzdata-legacy` needs `tzdata`, which is selected. Debian's installation
process also uses tools such as `awk`, `openssl`, and `debconf`. We read
data directly and generate the bundle in Go, so these tools do not become
image inputs. A changed dependency field stops resolution for review.
`depends_arm64` records the platform-specific dependency declarations for
`zlib1g` and `libstdc++6`. See [runtime coverage](../docs/family.md)
for libraries omitted from this curated subset.

## Authentication

The CLI follows Debian's [archive trust chain](https://manpages.debian.org/trixie/apt/apt-secure.8.en.html).

1. Request only `trixie`, `trixie-updates`, and `trixie-security` on
   `https://snapshot.debian.org`. Verify the signed plaintext with
   [gpgv](https://manpages.debian.org/trixie/gpgv/gpgv.1.en.html) using the
   pinned public keyring. Check the required primary fingerprint, origin,
   label, suite, codename, and dates.
2. Check the size and SHA-256 of each architecture's `main` index against
   its signed release before decompression. Choose the highest Debian version
   across the three suites. A tie keeps the first suite in the order above.
   Conflicting digests for the winning version fail verification.
3. Derive each archive location from the suite's snapshot root and the
   authenticated `Filename` under `pool/`. Check size and SHA-256 before
   reading the binary package name, version, architecture, or payload.

A release must already exist at the requested timestamp. For a refresh,
`Valid-Until` must also cover the current time. Updates and security require
this field. Debian's stable release can omit it. Updates also reject a signed
release date older than the previously locked one. Historical replay requires
the exact locked release digest and checks validity at the pinned timestamp.
A newer release cannot silently replace an older one.

## Keyring provenance

[debian.gpg](keys/debian.gpg) contains five public keys from
[Debian FTP Masters](https://ftp-master.debian.org/keys.html). The verifier
requires the [Debian 13 archive signing key](https://lists.debian.org/debian-devel-announce/2025/04/msg00001.html)
for the main and updates repositories and the Debian 13 security signing key
for security. The two Bookworm keys and Trixie's stable release key let `gpgv`
check additional signatures. A co-signature alone cannot satisfy the policy.

| File under `https://ftp-master.debian.org/keys/` | Primary fingerprint |
| --- | --- |
| `archive-key-12-security.asc` | `05AB90340C0C5E797F44A8C8254CF3B5AEC0A8F0` |
| `archive-key-12.asc` | `B8B80B5B623EAB6AD8775C45B7C5D7D6350947F8` |
| `archive-key-13-security.asc` | `5E04A1E3223A19A20706E20F9904613D4CCE68C6` |
| `archive-key-13.asc` | `04B54C3CDCA79751B16BC6B5225629DF75B188BD` |
| `release-13.asc` | `41587F7DB8C774BCCF131416762F67A0B2C39DE4` |

To reproduce the keyring, check each fingerprint independently against
Debian's archive keyring, then concatenate the binary outputs of
`gpg --dearmor < file.asc` in table order. Compare with the SHA-256 pinned in
[release.go](../internal/debian/release.go). Key rotation and revocation
require an explicit review of the keyring and signer policy. The CLI never
imports keys into a user's GnuPG home.

The [offline test fixtures](../internal/debian/testdata) are the original
`InRelease` and `main/binary-amd64/Packages.xz` from
[trixie-updates at 20261231T000000Z](https://snapshot.debian.org/archive/debian/20261231T000000Z/dists/trixie-updates/).
Both architectures share that index digest.
