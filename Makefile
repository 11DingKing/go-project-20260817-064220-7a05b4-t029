GOCMD := go
BINARY := goldpricer

.PHONY: build run test fmt vet tidy verify clean docker docker-multi

build:
	$(GOCMD) build -o $(BINARY) ./cmd/goldpricer

run: build
	./$(BINARY) compute --prices examples/prices.json --stores examples/stores.json \
		--inventory examples/inventory.json --state-dir ./.goldpricer --out ./output

test:
	$(GOCMD) test -timeout=120s -count=1 ./...

fmt:
	$(GOCMD) fmt ./...

vet:
	$(GOCMD) vet ./...

tidy:
	$(GOCMD) mod tidy

verify:
	$(GOCMD) mod verify

clean:
	rm -f $(BINARY)
	rm -rf ./.goldpricer ./output

docker:
	docker build -t goldpricer:1.0 .

docker-multi:
	docker buildx build --platform linux/amd64,linux/arm64 -t goldpricer:1.0 .
