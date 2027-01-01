# Building the image family

Use Go 1.26 or newer, GNU Make, `gpgv`, and a local Linux Docker engine on
the host architecture. The CLI accepts local Unix sockets, including Docker
Desktop on macOS. No registry login is needed. Use `IMAGE=static` (default),
`base-nossl`, `base` or `cc`. The [runtime checks](../docs/family.md) for
dynamic images need C and C++ compilers on Linux or Zig on macOS.

```sh
make tools fetch
make build OFFLINE=1
make inspect OFFLINE=1
```

`make build` also works from a cold checkout with network access for tools,
Go modules, and [verified Debian inputs](../packages/README.md). Only
`make lock` refreshes the locks. `make check` stages the inputs before running
the build and verification offline. The online check also runs an isolated
[reference comparison](../docs/verification.md#reference-comparison).
For disconnected development, stage Go
modules with the same toolchain first. The pinned BuildKit and Buildx Linux
release binaries live under `.cache/tools/` by content digest.

The output directory is `out/<image>/`, defaulting to `out/static/`. Use `PLATFORM=linux/arm64` or
`PLATFORM=linux/amd64` on build and inspect for a single target. These builds
use separate directories such as `out/static-arm64/`.

| File | Contents |
| --- | --- |
| `oci.tar` | OCI image layout with one index, a runnable manifest per platform and the matching BuildKit provenance artifacts |
| `build.json` | Digests, path counts, layer sizes and inventory sizes |
| `amd64.inventory.jsonl.gz`, `arm64.inventory.jsonl.gz` | Per-path records outside the runtime image |

To inspect one generated file, run

```sh
gzip -dc out/static/arm64.inventory.jsonl.gz | jq 'select(.path == "/etc/localtime")'
```

The first line binds the inventory to the platform, manifest, config, recipe,
and lock. Each later line records a layer, path, file type, ownership, mode,
origin, and any link target or content hash. Generator records identify the
source revision by the digest of the generator and assembler sources. The CA
bundle lists the input certificate paths and hashes. These local inventories
and BuildKit provenance are unsigned. Signing belongs to the release rehearsal.

## Build isolation

1. The CLI authenticates the locks and archives. It imports a disposable tool
   image from an empty filesystem with only the Go assembler and the
   [pinned native tools](../internal/builder/tools.go). It uses a fresh Docker
   configuration and never pulls a parent or builder image.
2. The assembler runs without networking as UID/GID 65532 on a read-only
   filesystem with all capabilities dropped. It reads verified archive bytes,
   selects the recipe's files, creates UTC, CA and identity data, and writes
   ordered layer archives with numeric ownership and epoch timestamps. It executes no
   Debian scripts or target binaries.
3. A new BuildKit daemon uses the native snapshotter and its bundled Dockerfile
   frontend. Its disposable container has no network, host mounts, host Docker
   socket, credentials, or existing layer cache. It needs the Linux
   `SYS_ADMIN` capability for temporary filesystem mounts. Docker's default
   AppArmor profile blocks those mounts, so the CLI uses
   [the BuildKit AppArmor exception](https://github.com/moby/buildkit/blob/master/docs/rootless.md#docker)
   only for this disposable daemon. It drops the default capabilities and
   adds back `SYS_ADMIN`, `SYS_CHROOT`, `CHOWN`, `DAC_OVERRIDE`, and `FOWNER`.
   The assembler and runtime receive none of those permissions. Buildx connects
   over a private socket inside that container. The CLI requires the exact
   [scratch Dockerfile](static.Dockerfile) and checks the complete resolved
   Bake plan before building. Each target's context has just its Dockerfile
   and its ordered local archives. The CLI removes the temporary daemon and tool image.
4. Go reads each exported OCI descriptor, checks the target lock label and
   nonroot configuration, and compares decompressed entries against the
   expected files. `make inspect` independently regenerates expectations from
   authenticated inputs and compares the inventory bytes. BuildKit records
   run-specific provenance, so compare runnable manifest, config, layer and
   inventory digests separately from the top-level index digest.

Each image has no entrypoint. Supply an application matching its
[library contract](../docs/family.md). The account is `nonroot` with home `/home/nonroot`.
The default timezone is UTC. The TLS bundle is at
`/etc/ssl/certs/ca-certificates.crt`. When the root is read-only, mount a
writable tmpfs at `/tmp` with mode `1777` for applications that need it.
