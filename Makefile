GOROOT ?= /home/reynboo/go
GOPATH ?= /home/reynboo/gopath
GOENV = GOROOT=$(GOROOT) GOPATH=$(GOPATH) PATH="$(GOROOT)/bin:$(PATH)"

.PHONY: web build test run-server clean docker-build docker-up docker-down

web:
	cd web && npm install && npm run build

build: web
	$(GOENV) go build -o bin/nodos-server ./cmd/nodos-server
	$(GOENV) go build -o bin/nodos-agent ./cmd/nodos-agent

test:
	$(GOENV) go test -v ./...

run-server: build
	./bin/nodos-server --addr :8080 --data-dir ./data

docker-build:
	docker build --target server -t nodos-server:latest .
	docker build --target agent -t nodos-agent:latest .

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

clean:
	rm -rf bin data web/dist
