# Private release and recovery

These instructions cover the standalone rehearsal. For routine private
releases use the [weekly catalog](operations.md), which calls the same
native gates with separate packages and a version 2 signed release record.

The [manual workflow](../.github/workflows/rehearse.yml) runs on the reviewed
`main` commit in `fewerparts/distroless`. Select **Actions → Private release
rehearsal → Run workflow**. Only use the dedicated private packages.
The tool derives both names from the image and accepts no registry URL.

| GHCR package under `fewerparts` | Purpose |
| --- | --- |
| `distroless-rehearsal-<image>-candidates` | A run-specific build, native reports and signed evidence |
| `distroless-rehearsal-<image>` | Verified dated releases, their evidence and the rolling `debian13` tag |

Check that the organization permits private package creation. GitHub
[creates GHCR packages privately](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry).
Existing packages must be private and linked to this repository. The workflow
checks visibility again after creation. It never changes visibility, publishes
release notes or grants access. Keep the packages private even after rehearsal.
The source repository, Actions logs, job summaries and Sigstore transparency
records are public. Only use inputs suitable for public disclosure.

## Exercise the release path

Use a UTC date and a sequence starting at 1 for each date. Record the index and
both platform digests from each publish job. Wait for a run to finish before
dispatching another for the same image. These examples use the tags from
the 2027-01-01 rehearsal. Choose fresh tags for new releases.

| Mode | Image | Tag | Expected rolling digest | Result |
| --- | --- | --- | --- | --- |
| `seed` | `static` | `debian13-20270101.1` | `none` | First private release from the [previous locks](../tests/release/previous) |
| `release` | `static` | `debian13-20270101.2` | Index from the first run | Release reviewed current locks |
| `rollback` | `static` | `debian13-20270101.1` | Index from the second run | Restore the first index and its original manifests |

The seed uses the authenticated 2026-11-01 snapshot in a disposable checkout.
The next snapshot updates `base-files` from `13.8+deb13u7` to `13.8+deb13u8`
on each platform. The static upgrade must advance a package on each platform
without any downgrade. A rollback skips staging, building and signing.
For `base-nossl`, `base` and `cc`, dispatch `release` with `expected=none`
and the first available dated tag in each package. Record both native
checks per image. Use the current locked `static` dated release for shared
layer comparisons even when the rolling tag has been restored to the seed.

The usage job reports the elapsed interval and sum of completed runner seconds
excluding itself. The publish job records the unique compressed blobs plus
manifests, evidence and index bytes for one release. GHCR may deduplicate
content across releases. These measurements exclude candidates and billing
rounding.

## Static rehearsal results

On 2027-01-01, the two releases and rollback passed on native Linux amd64
and arm64. Each run checked the dated tag and digest before moving `debian13`,
then checked all three references on both platforms. Anonymous reads failed
for the private images and their evidence. Index values below are SHA-256
prefixes. Each linked run records the full digests.

| Run | Target tag | Index | Elapsed | Runner seconds | OCI bytes |
| --- | --- | --- | ---: | ---: | ---: |
| [Seed](https://github.com/fewerparts/distroless/actions/runs/53099039015) | `debian13-20270101.1` | `be068b0b974f` | 8m 42s | 696 | 1,993,483 |
| [Upgrade](https://github.com/fewerparts/distroless/actions/runs/53100020857) | `debian13-20270101.2` | `69b4caedb32b` | 8m 37s | 684 | 1,993,461 |
| [Rollback](https://github.com/fewerparts/distroless/actions/runs/53101028610) | `debian13-20270101.1` | `be068b0b974f` | 3m 25s | 290 | 1,993,483 |

The upgrade changed only `base-files` on both platforms. Rollback restored
the first index, both original manifests and the same signed evidence.
Both dated tags stayed in place. The rollback row measures the restored
content again. It required no new image build or signature.

<details>
<summary>Full static digests for recovery</summary>

```text
debian13-20270101.1
Index    sha256:be068b0b974ffd897eb781e462ed7ad5a31ccd7d1717112939362e575c07d827
amd64    sha256:7c226a9093aef9c8abcf6f2669a1aed9af2f707c21ce4091db55b5b6ba4cb599
arm64    sha256:96b7e51f1a958a1e0e8b7b0945915e8c6a699b4d474c8fd8aaf87cef73e15c7f
Evidence sha256:de1c8a208e37802079431a02ff7405c7ce1f0bb974722a7911fe116331a1303c

debian13-20270101.2
Index    sha256:69b4caedb32bbacfdd7c88a85b730d2ba1ebd7ba9bdd0af88ce9542390a09d93
amd64    sha256:d79ad7cfdc196a8d8ce3248ca4c7b05da231f055f40e67273c69a82f8583f862
arm64    sha256:f87afc4bf0128cc9aab99eb905a3d0e1c4565eeafc42105bda7e7be41457ea94
Evidence sha256:721d95a44aeac382074c28e22ec713c4f9f02da3da6b2662f22d9d85d40b8c8d
```

</details>

## Verification and signing

1. Stage a scratch build once. Both native runners download the same index
   by SHA-256, reconstruct expected files from verified inputs and run
   `make verify OFFLINE=1`. Each stores its report, inventory, Trivy output
   and CycloneDX SBOM in the private candidate package.
2. Recompute the inventory from the reviewed inputs again in the signing job.
   Require both native runtime results, two clean reproductions per runner,
   matched package coverage, authenticated layer contents, BuildKit provenance,
   size limits and the [vulnerability policy](../policy/vulnerabilities.toml).
   Block critical findings and high findings with a fix. Require a Trivy
   database updated within 48 hours for new releases. A reviewed exception
   requires the exact image, package, version, vulnerability ID, reason,
   review PR URL and RFC 3339 expiry. No exceptions are enabled.
3. Only the signing job can request GitHub OIDC credentials. Pinned Cosign
   v3.1.7 [signs four blobs](https://docs.sigstore.dev/cosign/signing/signing_with_blobs/).
   The exact OCI index covers both attestation manifests. Each runnable
   manifest has its own signature. `release.json` binds source, commit,
   image, dated tag, index and hashes of all eight evidence files.
   The private OCI artifact at `sha256-<index hex>.evidence` has that index
   as its subject and carries all files and four detached Sigstore bundles.
4. Verify signatures against issuer `https://token.actions.githubusercontent.com`
   and identity
   `https://github.com/fewerparts/distroless/.github/workflows/rehearse.yml@refs/heads/main`.
   Replay the reports and inventories against the complete downloaded layout.
   Copy the original bytes, check the destination by digest and assign the
   immutable dated tag. Registry credentials come from the job token.
5. With read-only access, pull by dated tag and index digest on each native
   runner. Compare the loaded config, architecture and layer digests with the
   selected signed manifest. Run the native fixture. Require anonymous access
   to fail for image, manifest and evidence. Serialize changes by image,
   check the expected rolling digest and tag order again, then move
   `debian13` and repeat the checks including that tag.

The verification command for an individual downloaded blob and matching
bundle uses [Cosign blob verification](https://docs.sigstore.dev/cosign/verifying/verify/).
Keep the original bytes without reformatting JSON.

```sh
cosign verify-blob --bundle release.sigstore.json \
  --certificate-identity 'https://github.com/fewerparts/distroless/.github/workflows/rehearse.yml@refs/heads/main' \
  --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' release.json
```

Check each file hash against that signed catalog. The workflow performs
the complete verification including the `index`, `amd64` and `arm64`
bundles. A plain `cosign verify <image>` does not check detached bundles.

## Recovery

* Stop on a failed gate. Record the workflow run, commit, affected index and
  manifest digests. Inspect the actual registry state after an interruption.
  Keep dated tags, evidence and rebuild inputs. Never overwrite a dated tag
  with a different index. A new build needs the next available sequence.
* If a rolling check fails, the workflow attempts to restore the recorded
  previous digest after verifying its signatures, evidence and dated tag.
  It refuses to replace a third digest that appeared in the meantime.
  Both native runners repeat read-only checks after restoration. A cancelled
  workflow can interrupt recovery. Inspect the tag and use `rollback` with
  the actual current digest when needed.
* Without a safe previous release, keep access restricted, withdraw the
  failed rolling tag under maintainer review and investigate before retrying.
  Do not delete a shared manifest or change visibility. A move of `debian13`
  cannot repair a consumer pinned by digest. Notify affected consumers if any.
  Historical checks replay signed scans without the 48-hour freshness limit.
  They do not establish present-day vulnerability status.

For local failure testing, run `make test-release` after verifying a
dual-platform build with a fresh database. It uses an in-memory registry, a
throwaway test key and a simulated second native result. Set
`REHEARSAL_PREVIOUS` to an absolute path to a verified older `out/static`
directory to exercise the two-release rollback. The test never writes to GHCR.
Only the manual workflow qualifies a real release.
