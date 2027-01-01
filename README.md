# Fewer Parts Distroless

Opinionated distroless container images. Simple to use, understand, and rebuild.

Fewer Parts aims to compete directly with Google Distroless for production
workloads. We will test the same applications on both projects' Debian-based
images and document where our choices differ, including our nonroot default.

Status: research and design only. No image recipes, CI, agents, registry
publication, or scheduled automation are implemented.

Read [the upstream analysis and proposed architecture](docs/design.md) for the
package/build/release investigation, BuildKit tradeoffs, security requirements,
and operating model for one maintainer. Research date: 2026-11-06.

## Image contract

| Image | Proposed contents |
| --- | --- |
| `static` | Distribution/network/timezone data, identities, directories, NSS configuration, CA trust, package inventory |
| `base-nossl` | `static` plus glibc and ELF loader |
| `base` | `static` plus glibc, OpenSSL runtime, and required compression libraries |
| `cc` | `base` plus GCC/C++ runtime libraries |

Start with Debian 13, amd64 first, then arm64 with native runtime tests. Default
to nonroot UID/GID 65532; document this difference from Google's root variants.
Keep production images free of shells, package managers, and build tools. Any
future debug variants must be explicit. Consider language runtimes only when
there is clear demand and capacity to maintain them.

Build from authenticated Debian package inputs into an empty filesystem. This
project owns composition, verification, and delivery; Debian supplies most package
fixes. No independent distribution or general replacement for Bazel is planned.

## Proposed build flow

```text
Authenticated Debian metadata -> committed package lock
                                      |
                  fetch and verify exact package archives
                                      |
                   offline, deterministic rootfs assembly
                                      |
                 BuildKit + Buildx Bake -> OCI candidates
                                      |
            runtime tests / inventory / vulnerability policy
                                      |
                 sign evidence -> verify -> promote digest
```

BuildKit replaces execution and OCI assembly. A small validated manifest/lock and
tooling layer must preserve the package tracking, generated assets, inventory,
and tests that Google's Bazel rules already provide. BuildKit is not inherently
more secure or reproducible than Bazel.

## Planned distribution

GitHub Actions will build and test images on GitHub-hosted runners. GitHub
Container Registry (GHCR) will be the only image registry at launch. GitHub
Releases will list digests, changes, and instructions for verifying each image.

After publication, pull the current Debian 13 static image with this command.

```sh
docker pull ghcr.io/fewerparts/static:debian13
```

Public pulls will require no login. Use the rolling `debian13` tag to follow
updates or pin the digest from a release for an exact build. The same tag will
serve amd64 and arm64 once both pass native tests. See the
[GitHub distribution plan](docs/design.md#github-distribution) for versioned
tags, publication checks, retention, and rollback.

## Proposed repository layout

Keep all image definitions, tools, and tests in `github.com/fewerparts/distroless`
with `main` as the default branch. The suggested local checkout is
`~/Code/fewerparts/distroless`. Paths below are relative to the repository root.

```text
images/                       # Declarative image contracts and selections
packages/                     # Debian origins, archive trust, per-platform locks
rootfs/                       # Reviewed generated assets and filesystem rules
build/                        # Thin Dockerfiles, digest-pinned tool environment
  docker-bake.hcl             # Generated/validated family and platform matrix
tools/                        # Lock, assemble, inventory, verify, impact analysis
tests/                        # Unit, filesystem, runtime and Google comparisons
policy/                       # Trust, content rules, vulnerability exceptions
.github/workflows/            # Validate, update, release, rescan, health checks
docs/design.md                # Current detailed research and design
SECURITY.md                   # Future reporting channel and support commitments
LICENSE                       # Future maintainer-selected repository license
```

Only this README and the design document currently implement this proposal; the
listed build/tooling/policy files are not present.

## Maintenance model

Use deterministic automation for package updates, advisory correlation, testing,
release gates, and publishing. Agents propose explanations and fixes in restricted
sandboxes. They receive no release credentials and cannot waive security policy.

Begin with reviewed grouped update PRs, daily rescans, monitored workflow health,
and one supported distribution. Add selective automatic merging only after
measuring the complete update/release cycle and defining a narrow allowed-change
policy. No schedules are installed by these documents.

## First milestone

Produce static/amd64 from authenticated locked packages. Demonstrate file origin
tracking, scanner-recognizable package metadata, certificate trust, nonroot use,
and equal runnable image digests from two clean builds. Compare the same test
application on the Fewer Parts and Google Distroless static images. Rehearse
a private GHCR release, update, and rollback before expanding the image family
and platforms.
Publish support dates and recovery procedures before advertising a supported
image service.
