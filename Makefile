# firehose — make produces a single static binary, no CGO

VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo v0.0.0-dev)
-include .env
HOST    ?= 
LDFLAGS := -ldflags "-X github.com/mwyvr/firehose.Version=$(VERSION)"

# Server build. v1 runs on any x86-64 CPU; firehose gains nothing measurable
# from v2 or v3. Set here because some distributions' Go defaults higher.
# For ARM: make vps ARCH=arm64
ARCH    ?= amd64
GOAMD64 ?= v1

BIN    := bin/firehose
LINUX  := bin/firehose-linux-$(ARCH)
PKG    := ./cmd/firehose
DEVDIR := build/dev

.PHONY: all fmt vet test build vps dev deploy tidy snapshot clean edit bump force logs purge need-host \
	check lint race cover dead smoke

all: fmt vet test build

fmt:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

test:
	go test ./...

# What CI runs, before a push or a tag. Needs golangci-lint, and deadcode:
# go install golang.org/x/tools/cmd/deadcode@latest
check: fmt vet lint cover dead smoke vps
	@echo "check ok"

lint:
	golangci-lint run ./...

race:
	go test -race ./...

# race, plus a coverage profile; mock is only test helpers
cover:
	@mkdir -p build
	go test -race -coverprofile=build/coverage.out $$(go list ./... | grep -v /mock)
	@go tool cover -func=build/coverage.out | tail -1

# deadcode succeeds even when it finds some
dead:
	@out="$$(deadcode $(PKG))" || exit 1; if [ -n "$$out" ]; then echo "dead code:"; echo "$$out"; exit 1; fi

# the generated and sample configs must pass firehose check
smoke: build
	./$(BIN) init > bin/init.toml
	./$(BIN) -config bin/init.toml check
	./$(BIN) -config testdata/dev-config.toml check

build: tidy
	CGO_ENABLED=0 go build $(LDFLAGS) -o $(BIN) $(PKG)
	@go version -m $(BIN) | grep -q 'CGO_ENABLED=0' \
		&& echo "tripwire ok: $(BIN) built without cgo" \
		|| { echo "TRIPWIRE: $(BIN) was built with cgo"; exit 1; }

# Build for a Linux server, whatever machine this runs on.
vps: tidy
	CGO_ENABLED=0 GOOS=linux GOARCH=$(ARCH) GOAMD64=$(GOAMD64) go build $(LDFLAGS) -o $(LINUX) $(PKG)
	@go version -m $(LINUX) | grep -q 'CGO_ENABLED=0' \
		&& echo "tripwire ok: $(LINUX) built without cgo" \
		|| { echo "TRIPWIRE: $(LINUX) was built with cgo"; exit 1; }

tidy:
	go mod tidy

# Local goreleaser dry-run: builds the full release matrix into dist/
# requires: goreleaser v2 installed
snapshot:
	goreleaser release --snapshot --clean

# status exits 3 between runs; a run that failed has already stopped the target
STATUS := { systemctl status firehose.service --no-pager -n 0 || test $$? -eq 3; }

# The targets below act on a server: set HOST in .env, or make deploy HOST=name.
need-host:
	@test -n "$(HOST)" || { echo "set HOST in .env, or pass HOST=yourhost"; exit 1; }

# Build for the VPS, upload, try the new build's check on the live config,
# install, verify the deployed version, and kick an immediate run. A failed
# check leaves the server as it was.
deploy: need-host vps
	scp $(LINUX) $(HOST):/tmp/firehose.new
	ssh -t $(HOST) 'chmod +x /tmp/firehose.new; /tmp/firehose.new check \
		|| { rm -f /tmp/firehose.new; echo "NOT deployed: the new build rejects the config"; exit 1; }; \
		sudo install -m 0755 /tmp/firehose.new /usr/local/bin/firehose \
		&& rm -f /tmp/firehose.new \
		&& echo -n "deployed: " && /usr/local/bin/firehose version \
		&& sudo systemctl start firehose.service \
		&& $(STATUS)'

# Fetch the sample feeds (testdata/dev-config.toml) into a disposable
# directory and render the rivers there. Everything lands in build/dev.
dev: build
	@mkdir -p $(DEVDIR)
	@cp testdata/dev-config.toml $(DEVDIR)/config.toml
	./$(BIN) -config $(DEVDIR)/config.toml check
	./$(BIN) -config $(DEVDIR)/config.toml
	@echo ""
	@echo "dev run complete — open $(DEVDIR)/index.html  (health: $(DEVDIR)/firehose.html)"

# edit the remote config, check after
edit: need-host
	ssh -t $(HOST) '$(EDITOR) /etc/firehose/config.toml \
		&& /usr/local/bin/firehose check'

# restart the service, run respecting politeness
bump: need-host
	ssh -t $(HOST) 'sudo systemctl restart firehose.service \
		&& $(STATUS)'

# bypass systemd and fetch every feed now, or one: make force FEED=part-of-its-url. Run as the cache owner so root never
# creates files the service cannot write
force: need-host
	ssh -t $(HOST) 'sudo -u "$$(stat -c %U /var/lib/firehose)" /usr/local/bin/firehose -force $(if $(FEED),"$(FEED)") \
		&& $(STATUS)'

# recent service logs (journald). Passwordless without sudo once your user
# is in the systemd-journal group.
logs: need-host
	ssh -t $(HOST) 'sudo journalctl -u firehose.service --no-pager -n 200'

purge: need-host
	ssh -t $(HOST) 'sudo rm /var/lib/firehose/cache.db'
	$(MAKE) bump
	
clean:
	rm -rf bin build dist
