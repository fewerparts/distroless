# Fewer Parts Distroless

Opinionated distroless container images. Simple to use, understand, and rebuild.

Fewer Parts will offer a small set of Debian-based images that run as nonroot
by default. We’ll publish the build recipe and exact package versions for each
image so you can inspect its contents and rebuild it locally.

We verify the [static recipe](images/static.toml) on native Linux
amd64 and arm64. Each local OCI archive contains both runnable manifests and
BuildKit provenance by default. Every file traces to a verified package or a
reviewed generator. The [verification guide](docs/verification.md) covers
runtime checks, reproducibility and the pinned reference comparison. See the
[first native measurements](docs/static-results.md) for sizes and inventory costs.

## Quick start

Use Go 1.26 or newer, GNU Make, and `gpgv` from GnuPG. Run these commands
from the repository root. Building also needs a local Linux Docker engine.
The first run downloads Go modules, verified Debian archives and pinned
BuildKit and Buildx binaries. You need no registry credentials or parent image.

```sh
make help
make test
make tools fetch
make build OFFLINE=1
make inspect OFFLINE=1
```

Find the OCI archive at `out/static/oci.tar`, alongside `build.json` and the
compressed file inventories. See [local builds](build/README.md) for the
isolation model and how to inspect a path. Run `make check` for the full CI
sequence, including a Trivy database download and a separate pinned reference
comparison. Use `make validate test lint` for
quick checks without Docker. To work on one target, use

```sh
make build PLATFORM=linux/arm64
go run ./cmd/distroless validate images/static.toml
```

Only `make lock` updates the locks. It uses one snapshot timestamp for both
platforms and summarizes the changed packages and affected image. See
[Debian inputs](packages/README.md) for authentication, offline rebuilds,
and updates, or [contributing](CONTRIBUTING.md) for the recipe schema.

Read [the upstream analysis and proposed architecture](docs/design.md) for the
package/build/release investigation, BuildKit tradeoffs, security requirements,
and operating model for one maintainer. Research date: 2026-11-06.
The [implementation phases](docs/design.md#delivery-order) describe what to
build first and how to verify each step.

## Image contract

| Image | Proposed contents |
| --- | --- |
| `static` | Distribution/network/timezone data, identities, directories, NSS configuration, CA trust, package inventory |
| `base-nossl` | `static` plus glibc and ELF loader |
| `base` | `static` plus glibc, OpenSSL runtime, and required compression libraries |
| `cc` | `base` plus GCC/C++ runtime libraries |

Every Debian 13 (`trixie`) image will support both `linux/amd64` and
`linux/arm64` from the first build. Test each on native hardware in CI.
Run as UID/GID 65532 by default and support read-only root filesystems.
Omit shells, package managers, and build tools. The initial catalog has no root
or debug variants and no `latest` tag. Consider language runtimes only when
there is clear demand and capacity to maintain them.

## Building from scratch

Every Fewer Parts image starts from [`FROM scratch`](https://docs.docker.com/build/building/base-images/#create-a-minimal-base-image-using-scratch).
That gives us an empty filesystem. We build every layer ourselves without
pulling a Debian, Google Distroless, or other prebuilt base image.

Debian 13 supplies individual packages. For example, `static` uses certificate
and timezone data, while `base-nossl` adds the glibc runtime. Our Go tooling
verifies the packages and checks the selected inputs. During assembly it
generates assets such as the CA bundle. Each file must trace back to a locked
package or a reviewed generator.
See [image construction](docs/design.md#image-construction) for how we will
check this on both architectures.

## Proposed build flow

```text
Authenticated Debian metadata -> committed locks for amd64 and arm64
                                      |
                  fetch and verify exact package archives
                                      |
                 Go assembles local layer archives offline
                                      |
               FROM scratch + local layers -> OCI index per image
                                      |
            runtime tests / inventory / vulnerability policy
                                      |
                 sign evidence -> verify -> promote digest
```

BuildKit and Buildx Bake package the local archives for both architectures.
Assembly and export run offline once the tools and verified inputs are available.

## Verification

After building, run

```sh
make scan-tools
make verify OFFLINE=1
make benchmark
make compare
```

`make verify` inspects the archive, checks size limits, reconciles Trivy and
Syft with the verified Debian inputs and compares two clean offline rebuilds.
It runs a static Go fixture on the host architecture. See
`out/static/verification.json` for results and pending checks on the other
architecture. Use `make scan` to refresh scanner results independently.

Only `make compare` and the online `make check` that invokes it fetch the
[pinned reference](internal/comparison/pull.go). The reference never enters
image assembly. [Private release rehearsals](docs/rehearsal.md) sign the
index, both runnable manifests and the evidence from both native runners.
Local builds stay unsigned. No public images are available yet.

## Planned distribution

GitHub Actions will build and test images on GitHub-hosted runners. GitHub
Container Registry (GHCR) will be the only image registry at launch. GitHub
Releases will list digests, changes, and instructions for verifying each image.

After publication, pull the current Debian 13 static image with this command.

```sh
docker pull ghcr.io/fewerparts/static:debian13
```

Public pulls will require no login. Use the rolling `debian13` tag to follow
updates or pin the index digest for an exact multi-architecture release. The
same tag will select the matching amd64 or arm64 image automatically. See the
[GitHub distribution plan](docs/design.md#github-distribution) for versioned
tags, publication checks, retention, and rollback.

## Proposed repository layout

Keep all image definitions, tools, and tests in `github.com/fewerparts/distroless`
with `main` as the default branch. The suggested local checkout is
`~/Code/fewerparts/distroless`. Paths below are relative to the repository root.

```text
images/                       # TOML image recipes
packages/                     # Debian origins, archive trust, per-platform TOML locks
rootfs/                       # Reviewed generated assets and filesystem rules
build/                        # Scratch-based Dockerfiles and pinned build settings
  static.Dockerfile           # Scratch-only input for the generated Bake matrix
go.mod                        # Go module for project tooling
cmd/distroless/               # Go CLI entry point
internal/                     # Package locks, assembly, inventory, checks and unit tests
Makefile                      # Local and CI command shortcuts
tests/                        # Filesystem, runtime and compatibility fixtures
policy/                       # Trust, content rules, size limits, vulnerability exceptions
.github/workflows/            # Validate, update, release, rescan, health checks
docs/design.md                # Current detailed research and design
SECURITY.md                   # Future reporting channel and support commitments
LICENSE                       # Apache-2.0 license for project code
```

The CLI, recipe, package locks, offline build, verification, tests and native CI
are present. Release policy and publication will follow in later phases.

## Maintenance model

Use deterministic automation for package updates, advisory correlation, testing,
release gates, and publishing. Agents propose explanations and fixes in restricted
sandboxes. They receive no release credentials and cannot waive security policy.

Start with maintainer approval for merges and releases. The goal is a daily
automated release run that publishes only changed images after verification.
Rescan supported releases daily even when nothing changes. Urgent fixes can
run immediately. See the [release schedule](docs/design.md#release-schedule)
for review rules and failure handling. No schedules are installed yet.

## Roadmap

| Phase | Outcome |
| --- | --- |
| 1 | Validate package justifications, nonroot defaults, and scratch-only builds on both architectures |
| 2 | Lock Debian packages and report dependency changes for both architectures |
| 3 | Build both `static` images offline, record file origins and sizes, and export one OCI index |
| 4 | Independently verify file inventories and layers, measure overhead, and test runtime behavior and reproducibility |
| 5 | Rehearse a private multi-architecture release with signed inventories, reports, update, and rollback |
| 6 | Add `base-nossl`, `base`, and `cc` on both architectures |
| 7 | Publish verified images and reports, then automate daily releases of changed images |

The first milestone is a verified multi-architecture `static` image at the
end of phase 4.
The [delivery plan](docs/design.md#delivery-order) separates this milestone
from private release testing and public distribution.

## License

Project code is licensed under [Apache 2.0](LICENSE). Future images will
track the licenses of packaged components separately.
