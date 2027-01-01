# Fewer Parts Distroless design and Google Distroless comparison

Research date: 2026-11-06. This document separates observations from the upstream
repository from recommendations for this project. Links to `main` are mutable;
this is a design review of public source, not a security audit or verification of
published image bytes. No automation or registry publication has been configured.

## Direction

Compete directly with Google Distroless for production workloads. Give developers
a simpler way to choose a base image, understand why each package is present,
and reproduce the build locally with the same commands used in CI. Use Debian
packages and BuildKit, with public recipes and verifiable release evidence.

Google Distroless is our benchmark for application compatibility. The Fewer
Parts image contract defines what we support. We can choose different defaults,
package selections, or variants when they benefit users. For each deliberate
difference, explain the benefit, test the expected behavior, and document any
migration steps. For example, our nonroot default means applications that
write to root-owned directories may need changes to file ownership or mounts.

Start with `static`, then `base-nossl`, `base`, and `cc`, on amd64 and arm64.
Document which application dependencies call for each image. Add a variant only
when an existing image cannot meet a demonstrated need and the maintainer can
support its tests and updates. Prioritize the workloads developers need over
matching every upstream tag.

## What Google builds

Google's current [README](https://github.com/GoogleContainerTools/distroless)
identifies Debian 13 (trixie) as the distribution foundation. Distroless removes
unneeded runtime components; it does not mean distribution-independent or built
entirely from original source. Shells and package managers are excluded from
production variants. Debug variants intentionally add BusyBox. Root and nonroot
variants both exist; nonroot is not universal across all default tags.

The catalog includes static, base-nossl, base, cc, Java base and Java 17/21/25,
Node.js 22/24/26, and Python 3. Architectures differ by image: do not infer support
for a runtime from the broader base-image architecture list. Go and Rust can use
the static or native-library bases without needing dedicated language runtimes.
Python's current package configuration selects Python 3.13.

The actual sources are mixed. The [Node extension](https://github.com/GoogleContainerTools/distroless/blob/main/private/extensions/node.bzl)
downloads upstream Node archives pinned by SHA-256 and selects the executable and
license. The [Python configuration](https://github.com/GoogleContainerTools/distroless/blob/main/python3/config.bzl)
selects interpreter/stdlib Debian packages and native dependencies. Therefore a
Debian-based image need not get every runtime artifact from Debian.

## Package acquisition and composition

The [Debian manifest](https://github.com/GoogleContainerTools/distroless/blob/main/private/repos/deb/trixie.yaml)
selects timestamped snapshots for trixie, trixie-updates, and trixie-security,
architectures, and packages. Separate manifests exist for runtime-specific needs.
The [module extension](https://github.com/GoogleContainerTools/distroless/blob/main/private/repos/deb/deb.MODULE.bazel)
passes manifests and JSON locks to `rules_distroless` with automatic transitive
resolution disabled. Package selection is an explicit maintained contract.

The [package template](https://github.com/GoogleContainerTools/distroless/blob/main/private/repos/deb/package.BUILD.tmpl)
combines extracted package data, generated dpkg status metadata, and SPDX package
information. [Derived-package helpers](https://github.com/GoogleContainerTools/distroless/blob/main/private/util/deb.bzl)
retain metadata and SPDX information for transformed package layers. Assembly is
not simply an apt install followed by deletion of apt and a shell.

The base graph is defined in [static](https://github.com/GoogleContainerTools/distroless/blob/main/static/static.bzl),
[base](https://github.com/GoogleContainerTools/distroless/blob/main/base/base.bzl),
and [cc](https://github.com/GoogleContainerTools/distroless/blob/main/cc/cc.bzl):

```text
static ──┬── base-nossl
         └── base ── cc
```

- `static`: configured distribution data plus generated rootfs, passwd/group,
  home, `/tmp` with mode 1777, NSS configuration, os-release, and CA trust bundle.
  Its package list includes timezone data and media-types; see the
  [configuration](https://github.com/GoogleContainerTools/distroless/blob/main/static/config.bzl).
- `base-nossl`: static plus libc6.
- `base`: static plus libc6, libssl3t64, libzstd1, and zlib1g. See
  [base package selections](https://github.com/GoogleContainerTools/distroless/blob/main/base/config.bzl).
- `cc`: base plus libgomp1, libstdc++6, libgcc-s1, and gcc-14-base; see
  [cc configuration](https://github.com/GoogleContainerTools/distroless/blob/main/cc/config.bzl).

Our earlier glibc-only definition of `base` matched Google's `base-nossl` more
closely. Likewise omitting timezone data would be a compatibility difference,
not a free size optimization. Preserve these expectations in the initial contract
or clearly use different names and migration guidance.

Google retains [scanner metadata](https://github.com/GoogleContainerTools/distroless/blob/main/PACKAGE_METADATA.md)
in `/var/lib/dpkg/status.d/<package>` and companion md5sums files without needing
dpkg itself. These compatibility checksums are not the acquisition trust root;
use SHA-256 and authenticated repository metadata for that purpose.

## Tests, updates, and publication

The [CI workflow](https://github.com/GoogleContainerTools/distroless/blob/main/.github/workflows/ci.yaml)
checks the Bazel lock, builds image targets, runs unit tests, builds examples,
and runs an amd64-tagged image test selection. Static-image rules include CA
trust, os-release, and debug-image tests. These sources demonstrate meaningful
verification; they do not establish that every architecture gets equivalent
native runtime testing.

The [snapshot workflow](https://github.com/GoogleContainerTools/distroless/blob/main/.github/workflows/update-deb-package-snapshots.yml)
runs daily, proposes snapshot/lock updates, refreshes Python loader data and SBOM
test data, and creates or updates a bot PR. It documents a one-day default snapshot
buffer with an explicit skip option. This is conventional automation, not an LLM
making release decisions.

[Cloud Build](https://github.com/GoogleContainerTools/distroless/blob/main/.cloudbuild/cloudbuild.yaml)
invokes a [release script](https://github.com/GoogleContainerTools/distroless/blob/main/.cloudbuild/release.sh)
that sets up verified build tools and remote caching, then invokes the Bazel
sign-and-push target with a keyless identity. The project documents automatic
commit-driven publication and public cosign verification. Its README explains
that serving uses Artifact Registry while retaining the `gcr.io` address.

The [support policy](https://github.com/GoogleContainerTools/distroless/blob/main/SUPPORT_POLICY.md)
connects support to Debian and runtime lifecycles. Our policy must be equally
explicit, but fit the actual maintainer capacity.

## What BuildKit changes

Use BuildKit as the executor/image exporter, Buildx as the client, and
[Bake](https://docs.docker.com/build/bake/) as the declarative target matrix.
Keep image definitions in a small validated schema, with package acquisition and
rootfs assembly handled by narrow tools. Avoid a custom BuildKit frontend initially.

BuildKit provides dependency-graph execution, reusable stages, registry caches,
platform-aware builds, network-disabled RUN steps, and OCI exports. It also
supports SBOM and provenance generation. These are useful building blocks, not a
Debian resolver or a complete release security system. Bazel already supplies
structured dependencies and caching; ease of contribution is a hypothesis to
measure, not a guaranteed security or performance improvement.

Recommended flow:

```text
Daily updater: authenticated Debian metadata -> reviewed lock change
                                           |
                      fetch locked archives and verify SHA-256
                                           |
                   assemble on BUILDPLATFORM for TARGETARCH
                    (no target executable or package scripts)
                                           |
                 static -> base-nossl / base -> cc OCI targets
                                           |
                tests + inventory + vulnerability policy
                                           |
               candidate digest + evidence + signed identity
                                           |
                       verify and promote same bytes
```

Use a digest-pinned tools image and pinned Dockerfile frontend/BuildKit/Buildx.
Builder tools do not belong in the final rootfs. Run extraction and deterministic
asset generation with `RUN --network=none` after fetching inputs. Use native
build-platform tools to unpack target-architecture archives without QEMU; reserve
native target runners for execution tests. Trusted fetching must handle allowed
origins and redirects, archive hashes, size limits, retries, and retention.

Reuse local image targets/layers for the family graph. Do not copy four complete
rootfs trees when additive layers suffice. Keep production and debug outputs
explicitly separate. Do not modify source release tags during intermediate builds.

### Replace the guarantees, not only the syntax

| Existing capability | BuildKit-side responsibility |
| --- | --- |
| Debian manifest and locked package inputs | Schema-validated selections, authenticated resolver, committed locks |
| Package/architecture dependency graph | Generated Bake graph plus package-to-image impact index |
| Runtime asset rules | Reviewed deterministic generators for certs, identities, NSS, directories |
| Data/status/SPDX composition | File origin inventory, dpkg-compatible metadata, locked-input SBOM |
| Bazel cache | Protected BuildKit registry cache; isolate untrusted writers |
| Container structure and runtime tests | Explicit test jobs that depend on the produced digest |
| Sign-and-push | Separate trusted release identity, attest, verify, promote |

BuildKit can prune stages not needed for the selected output. Therefore an unused
`test` stage does not prove tests ran. Explicitly select tests in CI and make
successful verification a release prerequisite.

### Reproducibility and evidence details

[BuildKit reproducibility guidance](https://github.com/moby/buildkit/blob/master/docs/build-repro.md)
includes SOURCE_DATE_EPOCH and exporter timestamp rewriting. Also normalize modes,
ownership, ordering, generated content, compression, media types, and tooling.
Pin every external input, including the SBOM generator. Network reads hidden
inside RUN are not automatically complete package-level provenance: include the
lockfile and package digests in explicit evidence and bind it to the subject image.

Compare per-platform image manifests/configs/layers across two clean builds with
isolated caches. Provenance includes execution-specific data, so an index that
embeds provenance can differ despite identical runnable images. Define the
reproducibility boundary explicitly and report both artifact and evidence digests.
Do not disable evidence merely to make a top-level digest compare equal.

[BuildKit attestations](https://docs.docker.com/build/metadata/attestations/)
can be embedded in image indexes. Preserve them during publication and registry
copies, and test referrer support where used. The classic Docker image store
cannot preserve them; use registry or suitable OCI output for release verification.
Generated provenance is not itself a trusted signature or proof of a particular
SLSA level. Cryptographically bind evidence to the approved release identity.

## GitHub distribution

Launch with GitHub Container Registry (GHCR) as the sole registry. Run builds,
tests, updates, and releases in GitHub Actions. Use GitHub-hosted
[Linux runners](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)
for native amd64 and arm64 tests. No self-hosted runner, registry, or mirror is
planned for launch. Revisit mirrors if consumers report access or availability
problems.

### Image names and versions

Use the existing `fewerparts` organization and a single public repository,
`github.com/fewerparts/distroless`, with `main` as the default branch. The planned
local checkout is `~/Code/fewerparts/distroless`. Keep build commands independent
of the checkout location.

Publish each image directly under the organization namespace. Link all four
packages to the same source repository.

```text
ghcr.io/fewerparts/static:debian13
ghcr.io/fewerparts/base-nossl:debian13
ghcr.io/fewerparts/base:debian13
ghcr.io/fewerparts/cc:debian13
```

| Example suffix | Consumer behavior |
| --- | --- |
| `:debian13` | Follow the current approved Debian 13 release |
| `:debian13-YYYYMMDD.N` | Select a dated release with a daily sequence number starting at 1 |
| `@sha256:<digest>` | Pin exact content using the digest published in GitHub Releases |

Never reassign a dated tag to different content. Reject conflicting tags on
retry. Once both platforms are supported, publish one OCI index per image and
version. Record the index and each platform manifest digest so consumers can
pin the whole index or a single platform.

### Release and rollback

Keep candidates in a private GHCR package separate from the release package.
Before launch, rehearse two successive `static` releases and a rollback using
a private destination. In that rehearsal, skip public visibility changes and
announcements, test pulls with read access, and confirm anonymous pulls fail.

1. Build from a reviewed commit. Keep PR checks read-only. For
   [publishing](https://docs.github.com/en/actions/tutorials/publish-packages/publish-docker-images),
   grant `packages: write` to trusted publishing jobs using `GITHUB_TOKEN`.
   Set `org.opencontainers.image.source` to `https://github.com/fewerparts/distroless`.
   Grant `id-token: write` only to the signing job for keyless Cosign signing
   with GitHub OIDC. Only submit metadata suitable for public disclosure to
   public signing services.
2. Test and scan each candidate platform by digest. Require every advertised
   platform to pass. Sign the approved image and evidence. Verify the signatures
   against the expected issuer and release workflow identity.
3. Serialize promotions per image. Copy the approved image and evidence under
   the dated tag without rebuilding. Check the destination digest, signatures,
   SBOM, and provenance. Reject a stale promotion if a newer release has shipped.
4. For the first release of each image, inspect the entire release package before
   a maintainer makes it public. GHCR packages start private, even for public
   repositories. GitHub documents that [making a package public is irreversible](https://docs.github.com/en/packages/learn-github-packages/configuring-a-packages-access-control-and-visibility).
5. From clean runners without registry credentials, pull the dated tag and digest,
   check the selected platform, and verify the evidence. Move `debian13` to the
   verified digest and repeat the anonymous check.
   Publish GitHub release notes with the commit, package changes, digests, and
   verification commands only after these checks pass.
6. If verification fails, stop promotion. If the rolling tag already moved,
   restore the previous verified digest when safe and repeat the pull checks.
   If no safe release exists, withdraw the rolling tag and publish an advisory.
   Document affected digests for pinned consumers. Moving a tag cannot update
   their deployments.

Retain released digests, dated tags, evidence, and rebuild inputs throughout
the published support window. Before cleanup, check references from retained
indexes and rollback targets, including signatures and attestations. Limit
routine cleanup to unreferenced candidates and caches. Document the retention
window and recovery procedure before the first public release.

## Automation for one maintainer

Use deterministic programs for version checks, signature/hash validation,
dependency resolution, gating, and promotion. Agents assist with diagnosis and
review preparation. Build and release must remain functional when the agent
provider is unavailable.

| Work | Deterministic automation | Agent contribution | Maintainer responsibility |
| --- | --- | --- | --- |
| Package refresh | Fetch authenticated metadata, update locks, compute affected images | Explain package/file/API changes with source references | Review unusual changes |
| Advisory triage | Rescan supported digests; correlate source and binary packages | Draft applicability analysis | Approve exceptions and VEX statements |
| Test failures | Retain reproducer and logs, retry transient fetches within limits | Propose fix and regression fixture | Review code and contract changes |
| Release notes | Generate versions, digests, package deltas, evidence links | Improve explanation | Own support promises |
| Google compatibility drift | Compare upstream contracts/configurations to tracked baseline | Summarize meaningful differences | Choose whether to follow |

Give agent workers ephemeral sandboxes, limited egress and runtime budgets, and no
release, signing, repository-admin, or secret-store access. Treat issue text,
upstream changelogs, and downloaded content as untrusted input. Agent output is a
patch proposal; deterministic checks must reject edits outside the allowed scope.
An agent must not approve its own security exception, weaken gates, or expand its
permissions. A second agent review can help but is not independent security
approval.

Start with one grouped dependency PR and one deduplicated security work queue.
Update the same PR rather than opening a new one per package. Separate urgent
security updates from routine batches. Track reverse dependencies to rebuild
only affected images, with periodic complete builds to validate that selection.

A future automatic merge lane may allow only same-suite locked-package refreshes
with approved origins, no downgrades, no unexpected dependency additions, no
recipe/policy/workflow edits, full passing checks, and bounded impact. Keep
human review initially. Sensitive changes always need maintainer review.
A narrowly scoped GitHub App can create PRs that trigger CI automatically;
validate event behavior rather than assuming default GITHUB_TOKEN operations
start downstream workflows. See [workflow triggering](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/trigger-a-workflow).

Suggested operating cadence, not installed schedules:

- Daily: check packages and advisories; rescan released digests; deduplicate PRs.
- Per PR: schema/trust checks, affected builds, inventory and behavioral tests.
- Per release: trusted rebuild, platform tests, scan, evidence, promotion checks.
- Weekly: clean rebuild comparison, full matrix, Google contract drift report.
- Monthly: restore/rollback drill, retention review, stale exceptions/support audit.

Monitor time since last successful updater/rescan/release, unresolved findings,
failed jobs, PR backlog, evidence availability, CI minutes, and storage growth.
Monitor missed runs independently and alert the maintainer. GitHub can
[disable schedules after 60 days of inactivity in a public repository](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#schedule).
Provide a manual trigger for updates and rescans. Set concurrency and spend
limits, and retain a documented emergency manual path.
One developer can reasonably start with a small base catalog; broad language,
architecture, and support-version parity creates ongoing obligations agents do
not remove. Recruit a backup maintainer before promising continuous response.

## Security acceptance criteria

1. **Authenticated inputs.** Verify signed Debian Release/InRelease, index hashes,
   and package SHA-256. Restrict suite, origin and keys. Prefer mature APT/gpgv
   verification to handwritten cryptography. Debian archive authentication is not
   normally a signature on each downloaded .deb; [apt-secure](https://manpages.debian.org/trixie/apt/apt-secure.8.en.html)
   documents the trust chain and its limitations. Preserve verified metadata for
   historical rebuilds; never globally disable signature/freshness checks to make
   snapshots convenient.
2. **Controlled rootfs.** Extract no maintainer scripts. Reject traversal, device
   nodes, unexpected collisions, setuid/setgid, and file capabilities. Check
   symlink resolution within the intended root, allowing legitimate merged-/usr
   links. Generate required assets explicitly. Inspect all layers as well as the
   final filesystem to detect accidentally retained secrets or deleted payloads.
3. **Behavioral compatibility.** Exercise TLS trust with a local test endpoint,
   DNS via applicable resolvers, user lookup, timezone data, permissions, loader
   paths, required native libraries, and C/C++/cgo fixtures. Inspect ELF metadata
   with trusted tools; do not use arbitrary target executables for static analysis.
4. **Meaningful inventory.** Retain scanner-recognizable distro/package metadata,
   binary-to-source package mapping, license files, and source availability needed
   for redistribution. Reconcile input-derived and filesystem-discovered SBOMs.
   Include embedded/native dependencies when adding runtimes. Do not infer no
   vulnerabilities from scanner failure to recognize a stripped image.
5. **Actionable vulnerability policy.** Rescan old digests against current data,
   retain scanner/database versions, and use Debian's backport-aware information.
   Report critical and fixable high findings with reviewed, expiring exceptions
   where justified. Allow a documented improvement release that reduces risk when
   an unrelated unresolved finding otherwise blocks remediation. Never hide a
   finding by editing metadata or accepting an agent's unsupported VEX claim.
   [Debian tracker](https://security-tracker.debian.org/tracker/) is an important
   input, not a substitute for image inventory and runtime-specific advisories.
6. **Trusted delivery.** Pin Actions and builder images, isolate PR jobs/caches,
   use short-lived release identity, protect the default branch, and require
   explicit approval for release-policy changes. Bind signatures and attestations
   to exact manifest/index subjects. Verify at the final registry destination.
   Follow [GitHub's secure-use guidance](https://docs.github.com/en/actions/reference/security/secure-use).
7. **Deployment contract.** Default to nonroot, test read-only roots and dropped
   capabilities, and document writable mounts. Image metadata cannot enforce the
   consumer's network policy, seccomp, host patching, or runtime configuration.

Signed malicious content remains malicious. Reproducibility detects certain
unexpected build differences but cannot prove source safety. Neither BuildKit nor
Bazel guarantees secure inputs or a correct minimal package set.

## What is required beyond BuildKit

Use GitHub Actions, GHCR, mature Debian verification/extraction tools, one primary
scanner, an SBOM generator, and Cosign with tested consumer verification.
Select versions and confirm scanner support during the prototype. Avoid
adopting several overlapping security tools without a reason.
Keep a small typed CLI for manifest validation, lock/evidence generation, rootfs
assembly, affected-image calculation, and verification. It must work locally and
in CI with the same arguments. Provide source/license compliance, support dates,
release notes, rollback instructions, backup access, and registry retention.

## Comparing with Google Distroless

Run the same application tests on equivalent images from both projects,
starting with `static/amd64`. Publish the image digests, platform, runtime user,
test results, compressed and uncompressed sizes, package inventories, scanner
findings, and database timestamps. A lower finding count alone cannot establish
greater security.

Investigate unexpected differences. A failure against the Fewer Parts contract
blocks release. Report intentional differences alongside migration instructions.
Limit any drop-in compatibility claim to the images and workloads where tests
show that users can switch without changes.

## Delivery order

1. Approve image contents and naming; prototype static/amd64 from verified locks.
2. Demonstrate clean rebuild equality, scanner recognition, TLS, and nonroot use.
   Run the first comparison with Google Distroless and record migration steps.
3. Rehearse the private GHCR release, update, verification, and rollback cycle
   for static/amd64. Measure time, runner usage, and storage.
4. Add base-nossl, base, cc, and arm64 with native runtime checks. Enable update
   PRs, released-digest rescans, and monitoring. Complete the public GHCR checks
   for each image before announcing it.
5. Add restricted agent assistance after the deterministic pipeline is stable.
6. Consider a language runtime only if consumer demand justifies maintaining
   its version lifecycle and compatibility tests.

Measure the first complete build, update, release, and rollback cycle before
promising a delivery date or a remediation SLA.
