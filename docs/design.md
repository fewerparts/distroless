# Fewer Parts Distroless design and Google Distroless comparison

Research date: 2026-11-06. This document separates observations from the upstream
repository from recommendations for this project. Links to `main` are mutable;
this is a design review of public source, not a security audit or verification of
published image bytes. The first three phases provide recipe validation,
authenticated Debian package locks, native CI checks, offline assembly,
and a local OCI index. Scheduled updates and publication are still planned.

## Direction

Make it easy to choose a base image for production, understand why each package
is present, and reproduce the build locally with the same commands used in CI.
Use Debian packages and BuildKit, with public recipes and verifiable release
evidence.

Google Distroless is our benchmark for application compatibility. The Fewer
Parts image contract defines what we support. We can choose different defaults,
package selections, or variants when they benefit users. For each deliberate
difference, explain the benefit, test the expected behavior, and document any
migration steps. For example, our nonroot default means applications that
write to root-owned directories may need changes to file ownership or mounts.

Require `linux/amd64` and `linux/arm64` for every image from Phase 1 onward.
Start with `static`, then add `base-nossl`, `base`, and `cc` on both platforms.
Document which application dependencies call for each image. Add a variant only
when an existing image cannot meet a demonstrated need and the maintainer can
support its tests and updates. Prioritize the workloads developers need over
matching every upstream tag.

The first release targets [Debian 13](https://www.debian.org/releases/trixie/)
only. Select `trixie`, `trixie-updates`, and `trixie-security` explicitly so
that a new Debian stable release requires a deliberate migration. Refresh
locked packages within those suites as fixes arrive. All initial images run
as UID/GID 65532 by default and support read-only root filesystems. Omit
root and debug variants and the `latest` tag.

## Image construction

Fewer Parts builds every runtime layer. Each image starts with Docker's
[`FROM scratch`](https://docs.docker.com/build/building/base-images/#create-a-minimal-base-image-using-scratch),
which contributes zero filesystem layers. There is no upstream `scratch`
artifact to download, mirror, or maintain. Fewer Parts controls the recipes,
file selection, generated content, image configuration, signing, and updates.

### Why Debian packages

Debian provides versioned archives for both architectures, authenticated
[repository metadata](https://manpages.debian.org/trixie/apt/apt-secure.8.en.html),
and [security fixes for stable packages](https://www.debian.org/security/faq).
We can use individual files from those archives without inheriting a Debian
container filesystem. We rely on Debian's binary builds for those files and
remain responsible for refreshing locks, rebuilding, testing, and publishing.

A self-contained executable can run directly on scratch if it needs no other
files. Our `static` image adds shared data that applications often expect,
including CA certificates, timezones, and user records. The other images
add selected shared libraries and their loaders. Building those libraries
from upstream source would be a separate maintenance commitment.

### Allowed build inputs

1. Authenticate Debian metadata and fetch only locked archives. Keep tools,
   inputs, and generated output in separate locations.
2. Run the Go assembler offline. For each target, start with an empty file
   inventory. Select approved paths from package payloads and generate required
   files from reviewed inputs. Write deterministic tar archives directly so
   target ownership, modes, and links are independent of the host filesystem.
3. Give BuildKit a minimal local context containing only the approved archives
   and build instructions. Use [local tar extraction](https://docs.docker.com/reference/dockerfile/#adding-local-tar-archives)
   to add the layers. For example, a single-platform `static` target can use
   the following Dockerfile with its platform-specific context.

   ```dockerfile
   FROM scratch
   ADD static.tar /
   USER 65532:65532
   ```

4. For larger images, add the same locally generated archives in the same
   order, followed by the additional files. Never pull a parent image, even
   from our own registry.

   | Image | Local archives in layer order |
   | --- | --- |
   | `static` | `static.tar` |
   | `base-nossl` | `static.tar`, `glibc.tar` |
   | `base` | `static.tar`, `glibc.tar`, `openssl-and-compression.tar` |
   | `cc` | `static.tar`, `glibc.tar`, `openssl-and-compression.tar`, `cc.tar` |

5. Reject external stages, image-backed contexts, remote sources, and build
   overrides that bypass these rules. Check the resolved Bake configuration
   as well as the Dockerfile. Inspect every exported layer against the expected
   archive contents and metadata, including files later hidden or removed.
   Bind the input inventory and verification results to each manifest digest.

Keep tool installation, reference-image comparisons, and publishing separate
from image assembly. A cold build still needs tools and package downloads.
The offline build test starts with those inputs staged, an empty image and
layer cache, no registry credentials, and network access blocked for both
the assembler and the builder. Disabling networking only for Dockerfile
`RUN` instructions would leave image resolution unchecked.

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

### File provenance in existing projects

Google Distroless documents [per-package metadata and file checksums](https://github.com/GoogleContainerTools/distroless/blob/main/PACKAGE_METADATA.md)
in `/var/lib/dpkg/status.d/`. A scanner can associate paths in a package's
`.md5sums` file with that Debian package. Its [Debian SPDX generator](https://github.com/GoogleContainerTools/distroless/blob/main/private/pkg/debian_spdx.go)
also records the package archive's SHA-256 and links a generated package to
the input Debian package. These records alone do not show which generator produced
every file in the final image or which layer introduced it.

Canonical's [Chisel manifest](https://ubuntu.com/chisel/docs/latest/reference/manifest/)
offers a useful model for recording individual paths, their contributing
package slices, and original and modified file hashes. Fewer Parts will keep
scanner-compatible metadata in the image and publish the detailed inventory
alongside the release. Authenticate inputs using signed repository metadata
and SHA-256 regardless of scanner compatibility checksums.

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

## Go tooling and contributor workflow

Use one Go module at `github.com/fewerparts/distroless`. Keep argument parsing
and command dispatch in `cmd/distroless` and testable logic in `internal/`.
Use Go for recipe validation, lock generation, fetching, filesystem assembly,
inventory, affected-image selection, verification, and release decisions.
Use a statically linked Go program for the first runtime tests. Keep the
toolchain and test programs out of the published images.

Run `gpgv` with the [pinned Debian public keyring](../packages/README.md#keyring-provenance)
on both lock updates and replay. Go checks the authenticated index and archive
hashes directly. This keeps the same CLI usable on Linux and macOS without
an APT installation or a Debian builder image. Pin the verification toolchain
on release runners before publishing.
Use BuildKit for building images, Trivy for package discovery and
vulnerability scanning, and Cosign for signing. Keep Make and workflow YAML
thin so contributors can reproduce CI checks without a Python environment or
GitHub credentials.

See [contributing](../CONTRIBUTING.md) for the current commands. The table
also covers commands and runtime tests planned for later phases.

| Command | Expected behavior |
| --- | --- |
| `make help` | List targets, prerequisites, and the selected image and platform |
| `make validate` | Check the recipe locally and report errors by file and field |
| `make lock` | Refresh selected inputs and show the package changes for review |
| `make check-locks` | Reproduce the selected locks from signed Debian metadata |
| `make fetch` | Verify the locks and cache the exact package archives for offline use |
| `make tools` | Stage pinned native build tools without pulling a builder image |
| `make build` | Fetch verified locked inputs and build a local OCI image without rewriting locks |
| `make inspect` | Compare an existing OCI archive and its file inventories to verified inputs |
| `make test` | Run Go unit tests and applicable filesystem and runtime checks |
| `make scan` | Scan the selected image and report package coverage and findings |
| `make verify` | Check the selected candidate and produce a readable summary and machine-readable report |

Default to `IMAGE=static`. Validate, lock, build, scan, and verify both
platforms by default. Lock updates always cover both platforms to keep their
snapshots consistent. Allow a single-platform override for verification and
development, such as `make fetch PLATFORM=linux/arm64`. Local runtime tests
default to the host architecture, so an Apple silicon Mac tests the Linux
arm64 image. Run the same tests on native Linux runners for both architectures
in CI. Report
the platform and digest under test. Fail clearly if a requested native test
cannot run. A single-platform build cannot qualify for release.

Use short-lived feature branches, focused commits, and pull requests with
tests and documentation. Require maintainer review for changes to code,
recipes, workflows, and policy. Keep publishing credentials out of development
and PR checks.

### Recipes and package locks

Contributors edit TOML recipes such as `images/static.toml` to describe what
an image needs. The Go CLI resolves exact versions and generates a separate
TOML lockfile for each target platform. Commit the generated locks for review.

Generate `packages/trixie/amd64.lock.toml` and `packages/trixie/arm64.lock.toml`
from the same Debian snapshots. Each lock contains a format version, target
architecture, authenticated snapshot references, and one `[[package]]` entry
per resolved package. Record the actual package architecture separately so
architecture-independent packages can use `all`. Store Debian versions and
SHA-256 digests as strings.

Use a consistent field order and sort package entries by name and architecture.
Omit generation timestamps so identical inputs produce byte-identical locks.
Only `make lock` refreshes the lock. A normal build rejects inconsistent
recipes and locks and tells the contributor how to regenerate them.

The [Debian input workflow](../packages/README.md) keeps signed releases,
compressed indexes, and archives in a local cache keyed by SHA-256. Validate
fresh metadata against the current time when refreshing locks. To replay
the exact signed bytes from a reviewed lock, check that they were valid at
the locked timestamp. Reproduce every selected lock before fetching archives.
Check each archive's identity and match the recipe's package paths and
generator inputs before assembly.

## Verification and release reports

Implement the checks in Go. Make and GitHub Actions invoke the same commands.
For each check, report the image, platform, subject digest, result, and
expected and actual values on failure. Include the package or path when
applicable. A failed or missing required check returns a nonzero exit status.
Mark checks outside the local run's scope as pending. A release needs complete
results from both native runners for the exact candidate digests.

### Recipe and dependency review

Require a nonblank reason for each selected package. For example, the
following entry explains one dependency of `static`.

```toml
[[package]]
name = "ca-certificates"
reason = "Provide trust roots for outbound TLS connections"
paths = ["/usr/share/doc/ca-certificates/copyright"]
depends = "openssl (>= 1.1.1), debconf (>= 0.5) | debconf-2.0"
```

Reviewers assess the reason. Enforce the scratch origin, nonroot UID/GID,
and prohibited filesystem contents globally, so a recipe cannot opt out.
Compare the resolved inputs with the PR base and, for releases, with the
previous release of the same image and platform. Report added, removed,
upgraded, and downgraded packages, changes in source or archive digest, and
affected images. Reject undeclared dependencies. Route changes to package
membership, origins, downgrades, and same-version archive replacements to a
maintainer. The automated updater cannot approve them.

### File inventory

Require a signed inventory for every platform starting with the first release.
The Go package `internal/inventory` will generate records during assembly
and verify them against the exported image. Keep recipes and package locks
in Git. Generate the full inventory on every build without a database,
dedicated service, or manually maintained list of paths.

Derive expected paths from the recipe, verified package payloads, and
reviewed generators. As each regular file streams into its layer archive,
compute its SHA-256 and byte count in the same pass. For transformed files,
record both the source and output hashes. Record directories and links
without following them. Keep the history of replaced or removed entries and
derive the final filesystem view by applying the layers in order.

| Entry | Required record |
| --- | --- |
| All paths | Platform, layer position, path, type, mode, numeric UID/GID, and origin |
| Regular file | SHA-256 and byte size of the resulting content |
| Package input | Package name, version, architecture, archive digest, original path and file hash where applicable |
| Generated or transformed entry | Generator, source revision, recipe rule, and the inputs and hashes used |
| Link | Link target and link type |

Read each exported layer independently, verify it against the expected entries,
and attach its digest to the matching records. Reject unexplained additions,
omissions, replacements, deletions, or metadata changes, even when the final
filesystem appears correct. Check the final filesystem too. Verify that
Trivy identifies the expected runtime packages and versions before evaluating
its findings. Report any intentional exclusions from scanner coverage.

Write one compressed, versioned JSON Lines artifact per platform. Include
the platform manifest digest in the header. Record entries in deterministic
layer and archive order so replacements can be replayed. Omit volatile
timestamps. Keep run timings and signatures outside the inventory. A consumer
should be able to verify the signed artifact against a pinned image digest
and stream records for one path without downloading the image layers.

### Inventory performance

Benchmark the same verified inputs on each architecture with and without
inventory recording in a test harness. Keep recording mandatory for real
builds. Measure assembly overhead separately from the independent read and
decompression of exported layers. Report elapsed time, peak memory, path
count, payload bytes, and raw and compressed inventory sizes. Include a
fixture with many small files and another with large files. Use these
measurements to decide whether indexing or further optimization is needed.

### Size limits and reports

Measure compressed and uncompressed layer bytes for each platform. Sum the
compressed sizes of the runtime layers once per manifest, excluding the index,
config, and attestations. Compare this total with a reviewed per-image,
per-platform limit in `policy/`. Establish limits from the first measured
builds before release. Report the delta and largest changed files. Reject
over-budget candidates and require review for changes to the limits.

Generate a versioned JSON report and a readable summary from the same results.
Include package and file changes, size measurements, scanner coverage and
findings, exceptions, runtime tests, and clean rebuild results. Keep the full
path inventory separate from the runtime layers. Sign the report and inventory
against the platform manifest digest. Link them from GitHub Releases alongside
the index digest, SBOM, build provenance, and verification instructions.
Retain previous reports to show trends and support rollback investigations.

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
                 Go assembles local archives per target offline
                    (no target executable or package scripts)
                                           |
                    FROM scratch + archives -> OCI targets
                                           |
                tests + inventory + vulnerability policy
                                           |
               candidate digest + evidence + signed identity
                                           |
                       verify and promote same bytes
```

Pin the Go toolchain, BuildKit, its bundled Dockerfile frontend, and Buildx.
Follow the [image construction rules](#image-construction) without a builder
stage. Use native build-host tools to unpack target archives without QEMU and
native target runners for execution tests. Trusted fetching must handle allowed
origins and redirects, archive hashes, size limits, retries, and retention.
Do not modify release tags during intermediate builds.

### Replace the guarantees, not only the syntax

| Existing capability | BuildKit-side responsibility |
| --- | --- |
| Debian manifest and locked package inputs | Schema-validated selections, authenticated resolver, committed locks |
| Package/architecture dependency graph | Generated Bake graph plus package-to-image impact index |
| Runtime asset rules | Reviewed deterministic generators for certs, identities, NSS, directories |
| Data/status/SPDX composition | File origin inventory, dpkg-compatible metadata, locked-input SBOM |
| Bazel cache | Isolated build caches with clean offline rebuilds for verification |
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
retry. From the first private release, publish one OCI index per image and
version with a runnable manifest for each required platform. Record the index
and each platform manifest digest so consumers can pin either.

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
2. Require one runnable manifest each for `linux/amd64` and `linux/arm64`.
   Require the [verification reports](#verification-and-release-reports)
   for both platforms, including offline rebuilds and layer inventories.
   Check that the index references the same digests tested and scanned on
   native runners. Block promotion if either result is missing or failed.
   Sign the approved index, manifests, and evidence. Verify the signatures
   against the expected issuer and release workflow identity.
3. Serialize promotions per image. Copy the approved image and evidence under
   the dated tag without rebuilding. Check the destination digest, signatures,
   SBOM, provenance, reports, and inventories. Reject a stale promotion if a
   newer release has shipped.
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

Automatic merging, if enabled, may allow only same-suite locked-package refreshes
with approved origins, no downgrades, no unexpected dependency additions, no
recipe/policy/workflow edits, full passing checks, and bounded impact. Keep
human review initially. Sensitive changes always need maintainer review.
A narrowly scoped GitHub App can create PRs that trigger CI automatically;
validate event behavior rather than assuming default GITHUB_TOKEN operations
start downstream workflows. See [workflow triggering](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/trigger-a-workflow).

### Release schedule

Check Debian and rescan supported digests daily. Start with manual approval
for merges and publishing. Once the private rehearsal and reviewed public
releases demonstrate reliable verification and recovery, automate routine
publishing from approved changes on `main`. This can run while maintainers
still review every update PR.

Use a daily release window by default. Compare each image's effective inputs
against its last successful release, including locked packages, inherited
layers, recipes, generators, and pinned build tools. A change to `static`
affects the whole family. A change confined to `cc` affects only `cc`.
If no image inputs changed, record a successful check without creating tags
or release notes. If impact is uncertain, verify the full matrix before
deciding what to publish.

Even when only one platform's inputs change, run the [release checks](#release-and-rollback)
on both before promoting the index. A failed check leaves the previous release
in place and alerts the maintainer. Retry pending changes on the next run.
Allow an immediate run for urgent fixes through the same checks. If routine
releases become too frequent, batch them every two weeks while keeping daily
checks and the urgent path.

### When checks run

| Trigger | Required work |
| --- | --- |
| Pull request | Validate recipes and locks, show dependency changes, and build affected images on both platforms. Verify scratch origin, layer contents, nonroot behavior, size limits, scanner coverage, vulnerability policy, and runtime tests. |
| Release | Repeat PR checks in a trusted build. Compare isolated offline rebuilds, sign and verify evidence, and check destination pulls and digests. |
| Daily | Check packages and advisories, deduplicate PRs, rescan supported digests, verify signatures and evidence availability, and check for eligible releases. |
| Weekly | Repeat offline builds and verification across the full matrix. Compare compatibility, inventory, and size trends. |
| Monthly | Rehearse recovery and rollback, review retention, and audit expiring exceptions and support dates. |

Require affected PR checks before merging. Run compatibility comparisons in
isolation. Report upstream differences separately from contract failures.
Daily rescans produce dated findings without overwriting the signed report
from the original build.

Monitor the last successful update check, rescan, and release run, including
successful runs with no changes. Track the age of pending fixes, failed jobs,
PR backlog, evidence availability, CI minutes, and storage growth.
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
6. **Trusted delivery.** Pin Actions and build tools, isolate PR jobs/caches,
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

Use GitHub Actions, GHCR, mature Debian verification and extraction tools,
Trivy, an SBOM generator, and Cosign with tested consumer verification.
Pin tool versions and confirm Trivy recognizes the retained Debian package
metadata during the prototype.
Use the [Go CLI](#go-tooling-and-contributor-workflow) locally and in CI with
the same arguments. Provide source/license compliance, support dates, release
notes, rollback instructions, backup access, and registry retention.

## Comparing with Google Distroless

Pull pinned reference images only in a separate comparison job with no access
to the release build context or write access to its caches. Keep reference
images out of the normal build and native contract tests.
Run the same application tests on equivalent images from both projects,
starting with `static` on amd64 and arm64. Publish the image digests, platform,
runtime user, test results, compressed and uncompressed sizes, package inventories,
scanner findings, and database timestamps. A lower finding count alone cannot
establish greater security.

Investigate unexpected differences. A failure against the Fewer Parts contract
blocks release. Report intentional differences alongside migration instructions.
Limit any drop-in compatibility claim to the images and workloads where tests
show that users can switch without changes.

## Delivery order

Phases 1–4 deliver a verified local `static` image for both architectures
under one OCI index. Phase 5 tests the release process privately. Expand the
catalog only after the first update and rollback succeed.

### Phase 1 — Define and validate the first recipe

Add the Apache License 2.0 for project code. Track the licenses of redistributed
packages separately. Write one Debian 13 `static` recipe in TOML that declares
both `linux/amd64` and `linux/arm64`.
List the required packages, generated files, permissions, and default UID/GID
65532. Give each inclusion a reason. Make scratch the only permitted starting
point. Keep parent image references out of the recipe schema.
Set up the Go module, `make help`, `make validate`, and `make test`. Run recipe
validation and Go unit tests in a read-only GitHub Actions matrix on native
amd64 and arm64 runners.
Narrow any conflicting ignore rules so Git tracks recipes under `build/`.

**Done when** a clean checkout passes validation and unit tests locally and
on both runners. Tests reject a missing platform, a registry base reference,
a blank package reason, UID or GID zero, and unknown recipe fields before
any packages are fetched.

### Phase 2 — Lock and verify Debian inputs

Use established Debian tools to authenticate repository metadata. Record the
suite, snapshot, architecture, source and binary versions, archive locations,
sizes, and SHA-256 digests in a reviewed TOML lockfile. Keep lock updates separate
from fetching the exact locked archives. Retain the verified metadata needed
to rebuild from the lock. Record which files the recipe selects and which
inputs feed generated assets. Reconcile the list with both architectures,
including architecture-independent packages.

**Done when** the same verified snapshots and recipe reproduce both locks
byte for byte. Fetching rejects untrusted metadata, a swapped platform lock,
an incompatible package architecture, or a modified archive before assembly.
An update fixture identifies the changed packages and affected images.
An undeclared dependency fails validation.

### Phase 3 — Build the first local image

See the [local build guide](../build/README.md) for the commands, isolation
boundaries, and artifact layout.

Use the [offline build procedure](#allowed-build-inputs) to assemble `static`
from scratch on an empty builder. Generate identities, CA trust, NSS
configuration, and directories. Include timezone data, package metadata,
and licenses. Generate the [file inventory](#file-inventory) while writing
the archives. Measure compressed and uncompressed size for each platform.

**Done when** a clean checkout can export one local OCI index from verified
inputs with runnable manifests for amd64 and arm64. Verify each manifest
against its target lock and image configuration. Layer checks find no shell,
package manager, or build tools.
Tests reject unsafe paths, unexpected file collisions, and an external image
injected through a build context. No target binaries or package scripts run
during assembly.

### Phase 4 — Verify the first image

See the [verification guide](verification.md) for local and native CI checks,
reports, benchmarks and the isolated comparison.

Build the same static Go fixture for both architectures. Run it against each
candidate natively, then repeat it against the matching pinned reference in
the isolated comparison job.
Check DNS, TLS, timezones, user lookup, and writable paths under a read-only
root with capabilities dropped.
Set reviewed size limits using phase 3 measurements. Implement `make verify`
and the [verification reports](#verification-and-release-reports). Compare
Trivy's package inventory with the expected packages and filesystem SBOM.
Run two clean builds with isolated caches and record the first
[inventory benchmarks](#inventory-performance) on amd64 and arm64.

**Done when** both architectures pass the application tests as UID/GID 65532,
reject an untrusted TLS endpoint, and report the expected packages. An
unexpected file in an earlier layer must fail verification even if a later
layer deletes it. Tests must also reject altered bytes, incorrect ownership
or permissions, a redirected link, missing generator inputs, an exceeded
size limit, and a clean scan that missed an expected package. Cover both
hard links and symlinks. For each architecture, both builds must yield
identical inventory records and runnable manifest, config, and layer digests.
Record evidence digests separately
and explain [compatibility differences](#comparing-with-google-distroless).
This is the first implementation milestone.

### Phase 5 — Rehearse release and recovery privately

Follow the [private rehearsal runbook](rehearsal.md) and the
[release and rollback requirements](#release-and-rollback). Use a reviewed
release workflow, vulnerability policy, Cosign signatures, SBOM, and provenance.
Release one candidate, update a locked package, release again, and restore
the earlier rolling tag. Measure elapsed time, runner usage, and storage.

**Done when** pulling each private tag on both native runners selects the
expected manifest and verifies its digest. Anonymous pulls fail. Simulate a
failed arm64 check, a missing amd64 manifest, an unaccounted layer, a
signed report for the wrong digest, and a missing or tampered inventory.
Try swapping the two platforms' signed inventories.
Confirm that none can advance the rolling tag. Invalid evidence must also
prevent promotion.
Rollback restores the previous index digest and both platform manifests
without rebuilding or moving either dated tag. Record the recovery steps.

### Phase 6 — Expand the image family

Build [`base-nossl`, `base` and `cc`](family.md) from scratch using
the shared local archives. Test loader paths, shared libraries, OpenSSL, and C/C++/cgo
applications where applicable. Extend both locks and run the existing native
test matrix for every new image.

**Done when** all eight image and platform combinations build without parent
image pulls and pass their contracts. On each platform, verify that shared
layers have matching digests across images. A private pull on each architecture
must select the expected manifest from each image's signed index. Confirm
that a change confined to `cc` selects only `cc` and a shared `static` change
selects all four images.

### Phase 7 — Operate and publish the catalog

Exercise grouped update PRs, urgent fixes, released-digest rescans, missed-run
alerts, and manual recovery against private releases. Begin with reviewed
merges and releases. Set support dates and retention rules, verify
redistribution materials, and publish security reporting and rollback guidance.

Before making each release package public, review its contents and confirm
the [publication and rollback checks](#release-and-rollback). Keep candidates
private.

**Launch when** a simulated missed run triggers an alert, a maintainer can
recover the workflow, and clean clients on both architectures can pull and
verify the public dated tag, rolling tag, and digest without credentials.
Confirm that users can retrieve and verify each signed report and inventory.
Document how to trace a packaged file and a generated file to their inputs
using the published inventory alone.

**Done when** the [daily release workflow](#release-schedule) publishes an
approved update only to affected images, creates no release on an unchanged
run, and preserves the previous release on a failed check. Demonstrate all
three cases privately before enabling automatic public promotion.

### After launch

Use measured update and recovery times to decide what support commitments are
sustainable. Consider narrowly scoped automatic merges and restricted agent
assistance only after the deterministic workflows are reliable. Add a language
runtime only if demand justifies its maintenance and compatibility tests.

Start with downloadable inventories and the change summaries in each release.
If users need interactive lookups, add `distroless inspect` by path or package
and `distroless diff` between pinned releases. Defer historical search, a web
browser for inventories, dependency visualization, and cross-image analysis
until there is demand.
