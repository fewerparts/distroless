# First native static results

Both candidates and both pinned references passed the nine runtime checks in
[the January 1, 2027 CI run](https://github.com/fewerparts/distroless/actions/runs/53092501159)
at [commit 3128dfa](https://github.com/fewerparts/distroless/commit/3128dfa3ba7417f49178f34156a183df36ce37763645136f2ca7b73d921d0ac4).
Each native runner built both platforms and repeated the build twice with empty
layer caches. The platform manifests, configs, layers, uncompressed layer
digests and inventory bytes matched across rebuilds and across runners.

## Runtime and size

The static Go fixture ran as UID/GID 65532 with no capabilities, a read-only
root and writable `/tmp`. Both images loaded 148 trust roots, rejected the
untrusted endpoint and accepted the explicitly trusted one. User lookup,
DNS and timezone checks passed. The candidate started in `/` and the reference
in `/home/nonroot`. See [migration notes](verification.md#reference-comparison)
before switching a workload.

Sizes are runtime layer bytes. The candidate contains one layer and the
[pinned reference](../internal/comparison/pull.go) contains 13. The delta is
the candidate's compressed size minus the reference's compressed size.

| Linux | Candidate | Reference | Delta | Candidate raw | Reference raw |
| --- | ---: | ---: | ---: | ---: | ---: |
| amd64 | 535,749 | 860,478 | -324,729 | 2,641,408 | 3,425,792 |
| arm64 | 535,749 | 860,451 | -324,702 | 2,641,408 | 3,425,792 |

## Package coverage

Trivy 0.77.0 and Syft 1.58.0 found the same six Debian packages and versions on
both platforms in both images. The candidates also matched the corresponding
Debian locks. `base-files` was architecture-specific. The remaining packages
used `all`. Trivy reported zero findings with database schema 2 updated at
`2026-12-31T07:08:14.143578721Z`. This is a dated scan of these particular digests.

| Binary package | Version | Source package |
| --- | --- | --- |
| `base-files` | `13.8+deb13u8` | `base-files` |
| `ca-certificates` | `20250419+deb13u1` | `ca-certificates` |
| `media-types` | `13.0.0` | `media-types` |
| `netbase` | `6.5` | `netbase` |
| `tzdata` | `2026f-0+deb13u1` | `tzdata` |
| `tzdata-legacy` | `2026f-0+deb13u1` | `tzdata` |

## Inventory cost

The [benchmark procedure](verification.md#inventory-benchmarks) measures
the archive writer separately from independent verification. Times are
medians in milliseconds. Added time is the difference of the unrounded
write medians. Peak RSS in MiB follows the same stage order as the timings,
plain write / recorded write / verification.

| Linux | Workload | Plain | Recorded | Added | Verify | Peak RSS |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| amd64 | static | 2.25 | 4.06 | 1.81 | 21.81 | 22.2 / 22.6 / 19.8 |
| amd64 | small | 18.69 | 24.76 | 6.07 | 80.72 | 51.6 / 56.1 / 42.1 |
| amd64 | large | 0.82 | 4.89 | 4.07 | 9.23 | 36.0 / 36.2 / 13.5 |
| arm64 | static | 3.67 | 4.73 | 1.06 | 31.59 | 20.7 / 21.9 / 18.5 |
| arm64 | small | 21.95 | 28.56 | 6.62 | 116.43 | 50.6 / 55.8 / 39.4 |
| arm64 | large | 1.09 | 5.22 | 4.14 | 9.87 | 34.5 / 34.9 / 12.4 |

| Linux | Workload | Paths | Payload bytes | Inventory bytes | Gzip bytes |
| --- | --- | ---: | ---: | ---: | ---: |
| amd64 | static | 1,298 | 1,721,248 | 908,506 | 111,017 |
| amd64 | small | 8,192 | 524,288 | 3,514,468 | 361,689 |
| amd64 | large | 4 | 8,388,608 | 1,836 | 494 |
| arm64 | static | 1,298 | 1,721,248 | 908,506 | 111,026 |
| arm64 | small | 8,192 | 524,288 | 3,514,468 | 361,688 |
| arm64 | large | 4 | 8,388,608 | 1,836 | 494 |

Recording added less than 2 ms per static archive on these runners. Independent
layer verification took under 32 ms for static. The many-file test took the longest
to verify. Keep the sequential inventory for now and repeat the measurements
when larger runtime images arrive.

## Digests

The candidate index and attestation entries below identify each runner's
initial build. BuildKit records invocation metadata, so the enclosing index
may change during a rebuild. The inventory and runnable image digests are
the reproducibility checks. These local CI artifacts are unsigned.

### Linux amd64

| Subject or artifact | Digest |
| --- | --- |
| Candidate manifest | `sha256:f198bbbd9380fc35dfa41dcd794af6e26391b9abfb921891f6601e8a1306f9ec` |
| Config | `sha256:735d2a103562a3be0540b00651973fa3d48a37db870cabc49375934715595f09` |
| Layer | `sha256:2f1e827ed8f8fd0826c9120340b35a27f024f340afaa01113fec986a7a334266` |
| Inventory | `sha256:1ed64a8e4277ee0e4825580832e7d9539a0482921f67726647b2dfc19ba79e2a` |
| Candidate index with provenance | `sha256:164d8c2cb43717c50237efa6fa5b3ff27fd7290ebe43cce4d39140ef7f1413a8` |
| BuildKit attestation manifest | `sha256:59162e66525c9391eb9bbda2f451fbec4990e7781d73ef174dc74f449076f46e` |
| Fixture shared by both runs | `sha256:67adb061a1cc220790c9d05c1691d21e1daffbfb8cb2563d98c5e5bbe891401f` |
| Reference manifest | `sha256:89e00a7e78df216bcbf495e7f43135f03ddbd3e98024a4104731872d6c8cf3c6` |

### Linux arm64

| Subject or artifact | Digest |
| --- | --- |
| Candidate manifest | `sha256:cc91649df9ce4f3640d346fe33634c56fd1e31333bfbb8b89c302292e108b671` |
| Config | `sha256:11510c4d3c17553ea6642df4419ab6eb761c233c5714e8e5c493ff9349017ac4` |
| Layer | `sha256:5302e72e4b6d3a5a2abd07852e7beede1c201ca79d234eabbf4bb9b7096defec` |
| Inventory | `sha256:d99cd35be8fad2bfb081c0b4eac8a2c85a220e3844371c3d56813c6d20563ef3` |
| Candidate index with provenance | `sha256:0e0dba974a8bdedba1c2a09f74e0c2ddff9657aaf808a6faf24a52ac47821d99` |
| BuildKit attestation manifest | `sha256:cd418017aa087606ffbe873c7ab285d23aed118c7506845fa8e5ea1701ea6657` |
| Fixture shared by both runs | `sha256:0064965642ae8c9d50f614f183ec3eb7df30fd8e031ab1378fbaa9b31df4f990` |
| Reference manifest | `sha256:1bc76f0b74a48a40fc9856f2d412d6dded9c796c5bd36d7a3f4381f24b5f6bd3` |
