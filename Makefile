BIN ?= $(HOME)/.local/bin

build:
	go build -trimpath -ldflags "-s -w" -o wa .

install: build
	mkdir -p "$(BIN)"
	install -m 755 wa "$(BIN)/wa"
	ln -sf wa "$(BIN)/whatsapp"

test:
	go vet ./...
	go test -race ./...
	go test ./internal/ui -run Quick # times mean nothing with -race

# Pictures of all screens, with made-up people (needs Python with Pillow, on a Mac)
shots:
	WA_SHOTS=$(PWD)/tmp go test ./internal/ui -run Shots
	python3 tools/shot.py tmp/*.json

.PHONY: build install test shots
