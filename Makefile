.DEFAULT_GOAL := help
.PHONY: help dev dev-http test build build-bin clean bump publish

TYPE ?= patch
VERSION ?=
ARGS ?=
ADDR ?= 127.0.0.1:8080

help:
	@echo "Targets:"
	@echo "  make dev [ARGS='--cwd .']             Run MCP server over stdio"
	@echo "  make dev-http [ADDR=127.0.0.1:8080]   Run MCP server over Streamable HTTP"
	@echo "  make test                             Run go test -race and go vet"
	@echo "  make build                            Cross-compile all 6 platforms into dist/npm"
	@echo "  make build-bin                        Build local ./mypc-mcp binary"
	@echo "  make clean                            Remove build artifacts"
	@echo "  make bump [TYPE=patch|minor|major]    Bump version (or VERSION=x.y.z)"
	@echo "  make publish                          Test, commit, tag vX.Y.Z, and push to trigger CI publish"

dev:
	go run ./cmd/mypc-mcp $(ARGS)

dev-http:
	go run ./cmd/mypc-mcp --http $(ADDR) $(ARGS)

test:
	go test -race -v ./... && go vet ./...

build:
	node scripts/build-npm.mjs

build-bin:
	go build -trimpath -o mypc-mcp ./cmd/mypc-mcp

clean:
	rm -rf dist mypc-mcp mypc-mcp.exe .tmp

bump:
	node scripts/bump-version.mjs $(if $(VERSION),$(VERSION),$(TYPE))

publish:
	@set -e; \
	V=$$(node -p "require('./npm/mypc-mcp/package.json').version"); \
	if git rev-parse "v$$V" >/dev/null 2>&1; then \
		echo "Error: tag v$$V already exists. Run 'make bump' first." >&2; \
		exit 1; \
	fi; \
	go test -race ./... && go vet ./...; \
	if [ -n "$$(git status --porcelain)" ]; then \
		git add -A && git commit -m "chore: release v$$V"; \
	fi; \
	git push origin main; \
	git tag "v$$V"; \
	git push origin "v$$V"
