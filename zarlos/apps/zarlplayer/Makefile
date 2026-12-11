.PHONY: build test vet smoke demo
build:
	go build -o bin/zarlplayer .
test:
	go test -race ./...
vet:
	go vet ./...
smoke: build
	python3 scripts/smoke_terminal.py bin/zarlplayer
demo: build
	./bin/zarlplayer --demo
