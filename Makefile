.PHONY: all test test-unit test-acceptance docs site transcripts gendocs checkdocs check-determinism check-site-tool serve build clean

all: test build

build:
	go build -v ./...

test: test-unit test-acceptance

test-unit:
	go test -v ./internal/... ./tools/...

test-acceptance: transcripts

transcripts:
	go test -v ./acceptance -timeout 120s

gendocs:
	go run ./tools/gendocs site/content/reference

checkdocs:
	go run ./tools/checkdocs

docs: transcripts gendocs checkdocs

# Hugo is pinned as a tool in go.mod (ADR 0028 D2).
HUGO = go tool hugo --source $(CURDIR)/site

# Builds the complete site into site/public. --panicOnWarning turns a dropped
# raw HTML fragment or a deprecated setting into a failure (ADR 0028 D5).
site: docs
	$(HUGO) --destination $(CURDIR)/site/public --cleanDestinationDir --gc --panicOnWarning

serve: docs
	$(HUGO) server --bind 127.0.0.1

# ADR 0028 D3: the pinned Hugo must be free of known vulnerabilities.
# `govulncheck ./...` only sees what wtg imports, so Hugo is scanned as a binary.
check-site-tool:
	go build -o $(CURDIR)/.hugo-check github.com/gohugoio/hugo
	go tool govulncheck -mode=binary $(CURDIR)/.hugo-check; status=$$?; rm -f $(CURDIR)/.hugo-check; exit $$status

# ADR 0027 D5: the same binary must produce byte-identical transcripts on every run.
check-determinism:
	go test ./acceptance -count=1 -timeout 120s
	cat site/data/transcripts/*.json | shasum -a 256 > .transcripts.sha
	go test ./acceptance -count=1 -timeout 120s
	cat site/data/transcripts/*.json | shasum -a 256 | cmp - .transcripts.sha
	rm -f .transcripts.sha
