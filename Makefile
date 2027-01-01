IMAGE ?= static
PLATFORM ?=
SNAPSHOT ?=
OFFLINE ?= false
BASELINE ?=
export IMAGE PLATFORM SNAPSHOT OFFLINE BASELINE

.PHONY: help validate lock check-locks fetch tools build inspect scan-tools scan verify compare benchmark test test-release lint check

help:
	@printf '%s\n' \
		'Fewer Parts Distroless — Go 1.26+, GNU Make, and gpgv' \
		"Image: $$IMAGE   Platform: $${PLATFORM:-linux/amd64, linux/arm64}" \
		'' \
		'make validate     Check the selected TOML recipe' \
		'make lock         Refresh both Debian locks (optional SNAPSHOT=YYYYMMDDThhmmssZ)' \
		'make check-locks  Authenticate and reproduce reviewed locks' \
		'make fetch        Check locks and verify .deb archives' \
		'make tools        Prepare pinned BuildKit and Buildx binaries' \
		'make build        Assemble static from scratch and export out/static/oci.tar' \
		'make inspect      Check the exported OCI layers against verified inputs' \
		'make scan-tools   Stage pinned scanners and refresh the Trivy database' \
		'make scan         Reconcile Trivy and Syft with the package locks' \
		'make verify       Check an existing build and two clean reproductions' \
		'make compare      Test the pinned reference in isolation (online)' \
		'make benchmark    Measure inventory overhead on the native platform' \
		'make test         Run Go tests' \
		'make test-release Test private promotion in memory with a verified dual-platform build' \
		'make lint         Check formatting, module files, and go vet' \
		'make check        Run the native CI sequence, including the isolated comparison' \
		'' \
		'Example: make fetch IMAGE=static PLATFORM=linux/arm64' \
		'Stage inputs with make tools fetch, then use OFFLINE=1 for local builds.'

validate:
	go run ./cmd/distroless validate -platform="$$PLATFORM" "images/$$IMAGE.toml"

lock:
	go run ./cmd/distroless lock -platform="$$PLATFORM" -offline="$$OFFLINE" -snapshot="$$SNAPSHOT" "images/$$IMAGE.toml"

check-locks:
	go run ./cmd/distroless lock -check -platform="$$PLATFORM" -offline="$$OFFLINE" "images/$$IMAGE.toml"

fetch:
	go run ./cmd/distroless fetch -platform="$$PLATFORM" -offline="$$OFFLINE" "images/$$IMAGE.toml"

tools scan-tools:
	@case "$$OFFLINE" in 0|false|False|FALSE|f|F) go mod download ;; esac
	go run ./cmd/distroless $@ -offline="$$OFFLINE"

build inspect scan:
	go run ./cmd/distroless $@ -platform="$$PLATFORM" -offline="$$OFFLINE" "images/$$IMAGE.toml"

verify:
	go run ./cmd/distroless verify -platform="$$PLATFORM" -offline="$$OFFLINE" -baseline="$$BASELINE" "images/$$IMAGE.toml"

compare:
	go run ./cmd/distroless compare -offline="$$OFFLINE" -against="out/$$IMAGE$${PLATFORM:+-$${PLATFORM#linux/}}/verification.json"

benchmark:
	INVENTORY_BENCHMARK=1 go test -count=1 -v -run '^TestInventoryBenchmark$$' ./internal/rootfs

test:
	go test ./...

test-release:
	REHEARSAL_FIXTURE="$(CURDIR)/out/$$IMAGE" go test -count=1 -run '^TestPrivateRehearsal$$' ./internal/release

lint:
	@files="$$(gofmt -l cmd internal tests)" || exit 1; \
	if [ -n "$$files" ]; then printf 'Run gofmt -w on:\n%s\n' "$$files"; exit 1; fi
	go mod tidy -diff
	go vet ./...

check: validate test lint
	$(MAKE) tools fetch scan-tools
	$(MAKE) build OFFLINE=1
	$(MAKE) verify OFFLINE=1
	$(MAKE) benchmark
	@case "$$OFFLINE" in 0|false|False|FALSE|f|F) $(MAKE) compare $(if $(PLATFORM),,test-release) ;; *) echo 'Pinned comparison pending (offline)' ;; esac
