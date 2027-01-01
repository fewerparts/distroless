IMAGE ?= static
PLATFORM ?=
SNAPSHOT ?=
OFFLINE ?= false
BASELINE ?=
BASE ?= HEAD
REF ?= debian13
export IMAGE PLATFORM SNAPSHOT OFFLINE BASELINE BASE REF

.PHONY: help validate lock check-locks fetch tools build inspect scan-tools scan verify compare benchmark test test-release lint check check-family shared affected
.PHONY: weekly-check sources verify-release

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
		'make build        Assemble from scratch and export the selected OCI archive' \
		'make inspect      Check the exported OCI layers against verified inputs' \
		'make scan-tools   Stage pinned scanners and refresh the Trivy database' \
		'make scan         Reconcile Trivy and Syft with the package locks' \
		'make verify       Check an existing build and two clean reproductions' \
		'make compare      Test the pinned reference in isolation (online)' \
		'make benchmark    Measure inventory overhead on the native platform' \
		'make test         Run Go tests' \
		'make test-release Test private promotion in memory with a verified dual-platform build' \
		'make lint         Check formatting, module files, and go vet' \
		'make check        Verify the selected image and compare static in isolation' \
		'' \
		'make check-family Check both architectures for all images on the native runner' \
		'make shared       Reinspect four local builds and compare shared digests' \
		'make affected     Show affected images relative to BASE (default HEAD)' \
		'make weekly-check Preview Debian changes and effective image inputs without writing locks' \
		'make sources      Verify source files for every Debian package in the family' \
		'make verify-release Verify a public IMAGE at REF and export its evidence after launch' \
		'' \
		'Example: make fetch IMAGE=cc PLATFORM=linux/arm64' \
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
	REHEARSAL_FIXTURE="$(CURDIR)/out/$$IMAGE" go test -count=1 -run '^Test(PrivateRehearsal|CatalogLifecycle)$$' ./internal/release

weekly-check:
	go mod download
	go run ./cmd/catalog inputs
	go run ./cmd/catalog refresh

sources:
	go run ./cmd/catalog sources

verify-release:
	go run ./cmd/catalog verify -image="$$IMAGE" -ref="$$REF"

lint:
	@files="$$(gofmt -l cmd internal tests)" || exit 1; \
	if [ -n "$$files" ]; then printf 'Run gofmt -w on:\n%s\n' "$$files"; exit 1; fi
	go mod tidy -diff
	go vet ./...

check: validate test lint
	$(MAKE) tools fetch scan-tools
	$(MAKE) build OFFLINE=1
	$(MAKE) verify OFFLINE=1
	@if [ "$$IMAGE" = static ]; then $(MAKE) benchmark; fi
	@case "$$OFFLINE" in 0|false|False|FALSE|f|F) \
		if [ "$$IMAGE" = static ]; then $(MAKE) compare || exit 1; fi; \
		if [ -z "$$PLATFORM" ]; then $(MAKE) test-release; fi ;; esac

shared:
	go run ./cmd/distroless shared

affected:
	@go run ./cmd/distroless affected -base="$$BASE"

check-family: test lint
	@test -z "$$PLATFORM" || { echo 'check-family requires both platforms'; exit 1; }
	$(MAKE) tools fetch scan-tools IMAGE=cc
	@set -e; for image in static base-nossl base cc; do \
		$(MAKE) build verify IMAGE="$$image" OFFLINE=1; \
		case "$$OFFLINE" in 0|false|False|FALSE|f|F) $(MAKE) test-release IMAGE="$$image" ;; esac; \
	done
	$(MAKE) shared benchmark
	@case "$$OFFLINE" in 0|false|False|FALSE|f|F) $(MAKE) compare IMAGE=static ;; esac
