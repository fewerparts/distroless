IMAGE ?= static
PLATFORM ?=
export IMAGE PLATFORM

.PHONY: help validate test lint check

help:
	@printf '%s\n' \
		'Fewer Parts Distroless — Go 1.26+ and Make' \
		"Image: $$IMAGE   Platform: $${PLATFORM:-linux/amd64, linux/arm64}" \
		'' \
		'make validate   Check the selected TOML recipe' \
		'make test       Run Go tests' \
		'make lint       Check formatting, module files, and go vet' \
		'make check      Run validation, tests, and lint as in CI' \
		'' \
		'Example: make validate IMAGE=static PLATFORM=linux/arm64'

validate:
	go run ./cmd/distroless validate -platform="$$PLATFORM" "images/$$IMAGE.toml"

test:
	go test ./...

lint:
	@files="$$(gofmt -l cmd internal)" || exit 1; \
	if [ -n "$$files" ]; then printf 'Run gofmt -w on:\n%s\n' "$$files"; exit 1; fi
	go mod tidy -diff
	go vet ./...

check: validate test lint
