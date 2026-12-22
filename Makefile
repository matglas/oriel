GO ?= go
PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
PORT ?= 4139
IMAGE ?= oriel:local

.PHONY: build test fmt vet install uninstall run smoke docker-build docker-up docker-down clean

build:
	mkdir -p bin
	CGO_ENABLED=0 $(GO) build -mod=vendor -trimpath -o bin/oriel ./cmd/oriel

test:
	$(GO) test -mod=vendor -count=1 ./...

fmt:
	$(GO) fmt ./...

vet:
	$(GO) vet -mod=vendor ./...

# Install only the binary. Does not touch registry, config, or tools.json.
install: build
	@mkdir -p "$(BINDIR)"
	install -m 0755 bin/oriel "$(BINDIR)/oriel"
	@echo "Installed oriel into $(BINDIR)"
	@echo "Add it to PATH if needed: export PATH=\"$(BINDIR):\$$PATH\""

uninstall:
	rm -f "$(BINDIR)/oriel"

run: build
	./bin/oriel serve

smoke:
	./scripts/smoke.sh

docker-build:
	docker build --build-arg BD_VERSION=1.3.4 -t "$(IMAGE)" .

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

clean:
	rm -rf bin dist
