IMAGE ?= static
PLATFORM ?=
SNAPSHOT ?=
OFFLINE ?= false
export IMAGE PLATFORM SNAPSHOT OFFLINE

.PHONY: help validate lock check-locks fetch tools build inspect test lint check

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
		'make test         Run Go tests' \
		'make lint         Check formatting, module files, and go vet' \
		'make check        Run native CI checks, offline build, and independent inspection' \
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

tools:
	go run ./cmd/distroless tools -offline="$$OFFLINE"

build inspect:
	go run ./cmd/distroless $@ -platform="$$PLATFORM" -offline="$$OFFLINE" "images/$$IMAGE.toml"

test:
	go test ./...

lint:
	@files="$$(gofmt -l cmd internal)" || exit 1; \
	if [ -n "$$files" ]; then printf 'Run gofmt -w on:\n%s\n' "$$files"; exit 1; fi
	go mod tidy -diff
	go vet ./...

check: validate test lint
	$(MAKE) tools fetch
	$(MAKE) build OFFLINE=1
	$(MAKE) inspect OFFLINE=1
