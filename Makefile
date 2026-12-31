.PHONY: build install test fmt vet clean

# The version comes from the latest git tag, such as 0.1.0 or 0.1.0-3-gabc123.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//')

BINDIR ?= $(HOME)/.local/bin

build:
	go build -ldflags "-X main.version=$(VERSION)" -o yt ./cmd/yt

install: build
	mkdir -p $(BINDIR)
	@# Another program can be called yt too, see install.sh.
	@if [ -e "$(BINDIR)/yt" ] && [ "$$(readlink "$(BINDIR)/ytwatch")" != yt ]; then \
		install -m 755 yt "$(BINDIR)/ytwatch" && \
		echo "$(BINDIR)/yt is another program, so the command is ytwatch."; \
	else \
		install -m 755 yt "$(BINDIR)/yt" && \
		ln -sf yt "$(BINDIR)/ytwatch" && \
		echo "Installed yt in $(BINDIR)."; \
	fi

test:
	go test ./...

fmt:
	gofmt -w ./cmd ./internal

vet:
	go vet ./...

clean:
	rm -f yt
