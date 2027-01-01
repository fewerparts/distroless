# Image contracts

Each image starts with `FROM scratch`. The four Dockerfiles add locally
assembled tar archives in a fixed order and set `USER 65532:65532`.
No Dockerfile names another image. No target binary runs during assembly.
Choose the smallest image that supplies the libraries your application needs.

| Image | Adds to the preceding contract | Native fixtures |
| --- | --- | --- |
| [static](../images/static.toml) | Identities, directories, Debian release data, NSS configuration, networking data, CA roots and time zones | Static Go |
| [base-nossl](../images/base-nossl.toml) | glibc, dynamic loader, resolver, NSS, threading and math libraries | Static Go, C, cgo |
| [base](../images/base.toml) | OpenSSL 3, zlib, Zstandard and a link from OpenSSL's default trust file to the generated CA bundle | Previous tests plus OpenSSL and compression |
| [cc](../images/cc.toml) | GNU C++ standard library, GCC unwinder, OpenMP and their shared license | Previous tests plus C++ exceptions, demangling and OpenMP |

The glibc loader paths are `/lib64/ld-linux-x86-64.so.2` on amd64 and
`/lib/ld-linux-aarch64.so.1` on arm64. Merged-usr links resolve to the
selected Debian files. The assembler verifies ELF architecture, shared object
type, SONAME links, search paths and required libraries. It checks every
layer and the combined tree. BuildKit records existing parent directories
when a later layer adds children. The verifier records each appearance and
permits identical directories only. Changed permissions, origins, replacements,
whiteouts, missing files and unexpected layers fail verification.

## Deliberate limits

These are runtime subsets of [the locked packages](../packages/README.md).
They omit package installation tools, compilers, header files, shells, the
OpenSSL CLI, legacy provider, conversion modules and locale archives. Use
`cc` when an application requires `libgcc_s.so.1`, including for unwinding.
The glibc package declares `libgcc-s1` and the OpenSSL library package
declares the legacy provider. Their Debian dependency fields remain locked
for review. The smaller contracts select the files listed above and check
actual dynamic dependencies and runtime behavior. Test the application's
own plugins and optional features before deploying.

## Build and test

Use the [local prerequisites](../build/README.md). On Linux install the
native C and C++ toolchains with GNU OpenMP support. On macOS install Zig
(tested with 0.17.1). The macOS probes cross-compile for Linux on the host
CPU and link the C++ test against verified files from the selected layer.
Run the probes on native Linux via the local Docker engine. The compilers
and test binaries stay outside the images.

```sh
make tools fetch scan-tools IMAGE=cc
make build IMAGE=base OFFLINE=1
make verify IMAGE=base OFFLINE=1
make check-family
make shared
make affected BASE=main
```

The [C fixture](../tests/dynamic/fixture.c) exercises account and service
lookup, required and excluded libraries, a TLS client context with default
trust roots, and both compression libraries. The [cgo program](../tests/cgo/main.go)
performs user and host lookups. The [C++ fixture](../tests/dynamic/fixture.cc)
loads the GNU runtimes and catches a thrown value. Each dynamic program
must specify the correct ELF interpreter before it can run. All execute
with a read-only root and dropped capabilities. The report includes each
fixture's SHA-256 and check result.

`make shared` reconstructs all eight targets from local verified inputs and
checks the actual OCI archives and inventory sidecars. On each architecture,
each image must share the complete ordered prefix of compressed layer digests
and uncompressed DiffIDs with its predecessor. The report keeps `layer` and
`diff_id` for a single layer and uses `layers` for multiple layers.

`make affected` compares the working tree with `BASE` (default `HEAD`).
A `cc` recipe or compiler package selects only `cc`. A glibc change selects
all three dynamic images. A `static` change, new build tool or uncertain input
selects the whole family. A snapshot refresh with identical package entries
does not select an image by itself. CI prints the selection and exercises the
full matrix on both native Linux runners.

## Initial size budgets

Both [native CI jobs](https://github.com/fewerparts/distroless/actions/runs/53098562895)
verified these sizes for the 2026-12-31 Debian snapshot. Values include only
runtime layers. The [per-platform limits](../policy/) for the three dynamic
images allow 5% growth rounded up to a KiB. The [private rehearsal](rehearsal.md)
also measures storage for a signed release including its evidence.

| Image | Platform | Final paths | Compressed bytes | Uncompressed bytes |
| --- | --- | ---: | ---: | ---: |
| static | amd64 | 1,298 | 535,749 | 2,641,408 |
| static | arm64 | 1,298 | 535,749 | 2,641,408 |
| base-nossl | amd64 | 1,318 | 2,668,697 | 7,074,304 |
| base-nossl | arm64 | 1,316 | 1,961,732 | 5,960,704 |
| base | amd64 | 1,338 | 5,952,167 | 15,695,360 |
| base | arm64 | 1,336 | 5,597,308 | 14,347,264 |
| cc | amd64 | 1,356 | 7,115,312 | 18,812,928 |
| cc | arm64 | 1,354 | 6,690,069 | 17,403,392 |

The initial Trivy database dated 2026-12-31 reported
[CVE-2026-146838](https://security-tracker.debian.org/tracker/CVE-2026-146838)
as high severity in the locked glibc with no Debian 13 fix listed.
All three dynamic images include this package. No waiver is applied.
Review fresh reports and the [release policy](rehearsal.md) before promotion.
