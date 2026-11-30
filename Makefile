PROJECT := longhorn-timeline

.PHONY: build validate test ci clean

# Build the binary into bin/.
build:
	go build -o bin/$(PROJECT) ./cmd/$(PROJECT)

# Check formatting and run go vet. This target does not change any file.
validate:
	@unformatted="$$(gofmt -l cmd internal)"; \
	if [ -n "$$unformatted" ]; then \
		echo "These files need gofmt:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	go vet ./...

test:
	go test -count=1 ./...

# Run everything that must pass before a change is pushed.
ci: validate test build

clean:
	rm -rf bin

.DEFAULT_GOAL := ci
