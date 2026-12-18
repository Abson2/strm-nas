APP := strm-nas
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//' | grep . || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
IMAGE ?= $(APP):$(VERSION)
PLATFORMS ?= linux/amd64,linux/arm64

.PHONY: build run test race vet fmt tidy docker docker-push clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(APP) ./cmd/$(APP)

run: build
	STRM_ROOT=$(STRM_ROOT) DATA_DIR=$(DATA_DIR) PORT=$(PORT) ./bin/$(APP)

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -s -w .

tidy:
	go mod tidy

docker:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) -t $(APP):latest .

docker-push:
	docker buildx build --platform $(PLATFORMS) --build-arg VERSION=$(VERSION) -t $(IMAGE) --push .

clean:
	rm -rf bin dist
