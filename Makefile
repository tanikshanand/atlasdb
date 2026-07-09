.PHONY: build test run run-shell docker-build docker-up docker-down clean

build:
	mkdir -p bin
	go build -o bin/atlasdb ./cmd/atlasdb

test:
	go test -v ./...

run: build
	./bin/atlasdb start --config ./configs/atlasdb.yaml

run-shell: build
	./bin/atlasdb sql --config ./configs/atlasdb.yaml

docker-build:
	docker compose build

docker-up:
	docker compose up -d

docker-down:
	docker compose down

clean:
	rm -rf bin
	rm -rf data/node1 data/node2 data/node3 data/catalog.json data/wal.log
