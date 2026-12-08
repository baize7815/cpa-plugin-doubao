PLUGIN_ID := doubao
GO ?= go

.PHONY: test build vet clean

test:
	$(GO) vet ./...
	$(GO) test ./...

build:
	CGO_ENABLED=1 $(GO) build -buildmode=c-shared -trimpath -ldflags "-s -w" -o bin/$(PLUGIN_ID).dll ./cmd/doubao-plugin

vet:
	$(GO) vet ./...

clean:
	rm -rf bin
