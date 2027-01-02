# Fewer Parts Distroless

Minimal Debian 13 container images for Linux on amd64 and arm64. Each image
starts `FROM scratch`, runs as nonroot (UID/GID 65532), and includes CA
certificates and time zone data. There’s no shell or package manager.

| Image | Use it for |
| --- | --- |
| `static` | Statically linked binaries, including Go apps built without cgo |
| `base-nossl` | C and cgo apps that need glibc |
| `base` | Apps that also need OpenSSL 3, zlib or Zstandard |
| `cc` | C++ and OpenMP apps that need the GNU runtime libraries |

## Build a local image

Registry images are private. You can build any image locally without a
registry login. You’ll need Go 1.26+, GNU Make, `gpgv`, `jq`, and Docker
with the containerd image store.

From the repository root, build and tag `static` for your CPU.

```sh
image=static
arch=$(go env GOHOSTARCH)
make build IMAGE="$image" PLATFORM="linux/$arch"
dir="out/$image-$arch"
docker load -i "$dir/oci.tar"
docker tag "$(jq -r '.platforms[0].manifest' "$dir/build.json")" "fewerparts/${image}:local"
```

## Package a Go app

Create this `Dockerfile` in the directory containing your Go app’s `main`
package. The array form of `ENTRYPOINT` runs the binary without a shell.

```dockerfile
FROM fewerparts/static:local
COPY app /app
ENTRYPOINT ["/app"]
```

Build and run the app from that directory.

```sh
CGO_ENABLED=0 GOOS=linux go build -o app .
docker build -t my-app:local .
docker run --rm --read-only my-app:local
```

## Run a C++ binary

Repeat the [local build](#build-a-local-image) with `image=cc`. If you have a
Linux executable named `tool` built for your CPU, run it from its directory.

```sh
docker run --rm --read-only -v "$PWD/tool:/tool:ro" fewerparts/cc:local /tool
```

## Trace a file to its package

Back in the repository root, use the same shell as the local build. This
prints the `base-files` package version and archive digest for `/etc/debian_version`.

```sh
gzip -dc "$dir/$arch.inventory.jsonl.gz" |
  jq 'select(.path == "/etc/debian_version").origin.package'
```

[Image details](docs/family.md) · [Build options](build/README.md) ·
[Verification](docs/verification.md) · [Security](SECURITY.md) · [License](LICENSE)
