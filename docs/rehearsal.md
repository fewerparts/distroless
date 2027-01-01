# Private release and recovery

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

Use a UTC date and a daily sequence starting at 1. Record the index and
both platform digests from each publish job. Wait for the entire run to
pass before dispatching the next one. These example tags assume both
releases occur on 2027-01-01.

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
