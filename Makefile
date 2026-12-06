NAME    := mani
PACKAGE := github.com/alajmo/$(NAME)
DATE    := $(shell date +"%Y %B %d")
GIT     := $(shell [ -d .git ] && git rev-parse --short HEAD)
VERSION := v0.35.1

default: build

tidy:
	go get -u && go mod tidy

gofmt:
	golangci-lint fmt ./...

lint:
	golangci-lint run ./...
	deadcode .

# Checks that what is generated, or kept in step by hand, is up to date
check: check-tidy check-docs check-version

check-tidy:
	go mod tidy -diff

# The man page and the docs of the commands are generated from the code. The
# date in the header of the man page is the day it's generated, so it's left out
check-docs: gen-man
	@git diff --exit-code -I '^\.TH ' -- core/mani.1 docs/commands.md || { echo "The docs are not up to date: run make gen-man"; exit 1; }

check-version:
	@grep -q 'Version = "$(VERSION)"' core/tui/views/tui_help.go || { echo "core/tui/views/tui_help.go: Version is not $(VERSION)"; exit 1; }
	@grep -q '^## $(patsubst v%,%,$(VERSION))$$' docs/changelog.md || { echo "docs/changelog.md: no section for $(VERSION)"; exit 1; }

test:
	# Unit tests
	go test -v ./core/...

	# Integration tests
	./test/scripts/test --build --count 5 --clean

test-unit:
	go test -v ./core/...

bench:
	go test -bench=. -benchmem ./core/dao/... ./core/...

bench-save:
	@mkdir -p benchmarks
	go test -bench=. -benchmem -count=6 ./core/dao/... ./core/... > benchmarks/bench-$(shell date +%Y%m%d-%H%M%S).txt 2>&1

bench-compare:
	@if [ -n "$(OLD)" ] && [ -n "$(NEW)" ]; then benchstat $(OLD) $(NEW); fi

test-integration:
	./test/scripts/test --count 5 --build --clean

update-golden-files:
	./test/scripts/test --build --update

build:
	CGO_ENABLED=0 go build \
	-ldflags "-w -X '${PACKAGE}/cmd.version=${VERSION}' -X '${PACKAGE}/core/tui.version=${VERSION}' -X '${PACKAGE}/cmd.commit=${GIT}' -X '${PACKAGE}/cmd.date=${DATE}'" \
	-a -tags netgo -o dist/${NAME} main.go

build-all:
	goreleaser release --snapshot --clean

build-test:
	CGO_ENABLED=0 go build \
	-ldflags "-X '${PACKAGE}/core/dao.build_mode=TEST'" \
	-a -tags netgo -o dist/${NAME} main.go

gen-man:
	go run -ldflags="-X 'github.com/alajmo/mani/cmd.buildMode=man' -X '${PACKAGE}/cmd.version=${VERSION}' -X '${PACKAGE}/cmd.commit=${GIT}' -X '${PACKAGE}/cmd.date=${DATE}'" ./main.go gen-docs

release:
	git tag ${VERSION} && git push origin ${VERSION}

clean:
	$(RM) -r dist target

.PHONY: tidy gofmt lint check check-tidy check-docs check-version test test-unit test-integration update-golden-files build build-all build-test gen-man release clean bench bench-save bench-compare
