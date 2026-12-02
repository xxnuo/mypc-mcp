.PHONY: test build bump publish

TYPE ?= patch
VERSION ?=

test:
	go test -race -v ./... && go vet ./...

build:
	node scripts/build-npm.mjs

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
