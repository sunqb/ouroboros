.PHONY: build test dev verify verify-quick verify-real verify-docker

build:
	cd backend && go build -o bin/ouroboros ./cmd/ouroboros
	cd web && npm run build

test:
	cd backend && go test -race ./...
	cd web && npx tsc --noEmit

dev: build
	./backend/bin/ouroboros -addr 127.0.0.1:8080 -web-dir ./web/dist

verify:
	mkdir -p logs && bash scripts/verify.sh >logs/verify.log 2>&1 && cat logs/verify.log

verify-quick:
	bash scripts/verify.sh --quick

verify-real: build
	bash scripts/verify-real-agent.sh

verify-docker:
	bash scripts/verify-docker.sh
