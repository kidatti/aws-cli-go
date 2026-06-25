.PHONY: build test fmt clean

export GOTELEMETRY := off
export GOCACHE := $(CURDIR)/.cache/go-build

build:
	mkdir -p dist/mac/amd64 dist/mac/arm64
	mkdir -p dist/windows/amd64 dist/windows/arm64
	mkdir -p dist/linux/amd64 dist/linux/arm64
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -o dist/mac/amd64/aws-cli-go .
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o dist/mac/arm64/aws-cli-go .
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o dist/windows/amd64/aws-cli-go.exe .
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -o dist/windows/arm64/aws-cli-go.exe .
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o dist/linux/amd64/aws-cli-go .
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o dist/linux/arm64/aws-cli-go .

test:
	go test ./...

fmt:
	gofmt -w *.go

clean:
	rm -rf dist
