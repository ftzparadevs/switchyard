.PHONY: test lint build run bench demo traffic

test:            ## unit + integration tests with the race detector
	go test -race -count=1 ./...

lint:
	go vet ./...

build:
	CGO_ENABLED=0 go build -trimpath -o bin/ ./cmd/...

run: build       ## run with your own config.yaml
	./bin/switchyard -config config.yaml

bench: build     ## gateway overhead against a zero-latency mock
	./bin/switchyard -config deploy/bench.yaml & echo $$! > /tmp/sy.pid; sleep 1; \
	./bin/loadtest -key sk-sy-bench-0000000000000000 -c 50 -d 10s; kill $$(cat /tmp/sy.pid)

demo:            ## gateway + Prometheus + Grafana on localhost:3000
	docker compose -f deploy/docker-compose.yml up --build -d

traffic:         ## generate demo traffic for the dashboard
	./deploy/traffic.sh
