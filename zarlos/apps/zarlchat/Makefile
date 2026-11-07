.PHONY: build test demo
build:
	go build -o bin/zarlchat .
test:
	go test -race ./...
demo: build
	./bin/zarlchat --demo
