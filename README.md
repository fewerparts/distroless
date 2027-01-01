# Fewer Parts Distroless

Opinionated distroless container images. Simple to use, understand, and rebuild.

Fewer Parts will offer a small set of Debian-based images that run as nonroot
by default. We’ll publish the build recipe and exact package versions for each
image so you can inspect its contents and rebuild it locally.

Status: research and design only. No image recipes, CI, agents, registry
publication, or scheduled automation are implemented.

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

Every Fewer Parts image will start from [`FROM scratch`](https://docs.docker.com/build/building/base-images/#create-a-minimal-base-image-using-scratch).
That gives us an empty filesystem. We will build every layer ourselves without
pulling a Debian, Google Distroless, or other prebuilt base image.

Debian 13 supplies individual packages. For example, `static` uses certificate
and timezone data, while `base-nossl` adds the glibc runtime. Our Go tooling
will verify the packages, select files, and generate assets such as the CA
bundle. Each file must trace back to a locked package or a reviewed generator.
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

BuildKit and Buildx Bake will package the local archives for both architectures.
The build must work offline once the tools and verified inputs are available.

## Planned developer workflow

Write image recipes in TOML. A single Go CLI will run the same operations
locally and in GitHub Actions, with Make shortcuts and Trivy for vulnerability
scanning. By default, `make build` will build `static` for both architectures.
`make test` will run the application on the local machine's native architecture.
CI will run the tests on both.

```sh
make help
make validate
make build
make test
make scan
make verify
```

Use `make lock` to update both TOML package locks. A normal build reads the
committed lock for each platform. For a faster local build of just the ARM64
image, use `make build IMAGE=static PLATFORM=linux/arm64`.

## Planned verification

`make verify` will run the same Go checks used in CI and explain failures by
image, platform, and path. Each package needs a reason in the recipe. Reviews
will show dependency changes and image size growth against the last release.
Unexplained files, missing expected packages, or exceeded size limits will
block publication.

From the first release, each architecture will have a signed
[file inventory](docs/design.md#file-inventory) and verification report.
The Go tooling will generate and verify the inventory automatically. It will
ship as a compressed release artifact, adding no bytes to the runtime layers.
For example, the entry for `/etc/ssl/certs/ca-certificates.crt` will identify
the generator, its certificate inputs, and the layer containing the bundle.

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
  docker-bake.hcl             # Generated/validated family and platform matrix
go.mod                        # Go module for project tooling
cmd/distroless/               # Go CLI entry point
internal/                     # Package locks, assembly, inventory, checks and unit tests
Makefile                      # Local and CI command shortcuts
tests/                        # Filesystem, runtime and compatibility fixtures
policy/                       # Trust, content rules, size limits, vulnerability exceptions
.github/workflows/            # Validate, update, release, rescan, health checks
docs/design.md                # Current detailed research and design
SECURITY.md                   # Future reporting channel and support commitments
LICENSE                       # Planned Apache-2.0 license for project code
```

Only this README and the design document currently implement this proposal; the
listed build/tooling/policy files are not present.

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
