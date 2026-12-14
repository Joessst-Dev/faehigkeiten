GINKGO := go run github.com/onsi/ginkgo/v2/ginkgo

.PHONY: build vet test lint fmt check

build:
	go build ./...

vet:
	go vet ./...

test:
	$(GINKGO) -r -p --race --randomize-all

# golangci-lint also checks gofmt and goimports (see .golangci.yml).
lint:
	golangci-lint run

fmt:
	golangci-lint fmt

# The definition of done from the go-conventions skill.
check: build vet test lint
