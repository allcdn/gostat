COMPOSE := docker compose --env-file .env -f deploy/docker-compose.yml
DEMO_COMPOSE := MARIADB_PASSWORD=unused MARIADB_ROOT_PASSWORD=unused GOSTAT_SESSION_SECRET=unused GOSTAT_IP_HMAC_SECRET=unused GOSTAT_METRICS_TOKEN=unused docker compose -p gostat-demo --env-file /dev/null -f deploy/docker-compose.yml --profile demo

.PHONY: fmt test test-race vet build package-native run integration up down logs backup restore test-data test-data-reset test-data-clean test-data-status demo-up demo-down

fmt:
	find . -type f -name '*.go' -not -path './vendor/*' -print0 | xargs -0 -r gofmt -w

test:
	go test ./...

test-race:
	go test -race ./...

vet:
	go vet ./...

build:
	go build ./...

package-native:
	bash scripts/package-native.sh

run:
	go run ./cmd/gostat

integration:
	docker compose -f deploy/docker-compose.test.yml up --build --abort-on-container-exit --exit-code-from test

up:
	$(COMPOSE) up -d --build

down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f app

backup:
	bash scripts/backup.sh

restore:
	test -n "$(FILE)" || (echo "usage: make restore FILE=backup.sql.gz" >&2; exit 1)
	bash scripts/restore.sh "$(FILE)"

DEMO_DSN ?= gostat_demo:gostat-demo-password@tcp(127.0.0.1:13307)/gostat_demo?parseTime=true&loc=UTC&charset=utf8mb4
DEMO_SITE ?= 1
DEMO_DAYS ?= 35
DEMO_SESSIONS ?= 720
DEMO_INCLUDE_TODAY ?= true

test-data:
	GOSTAT_DB_DSN='$(DEMO_DSN)' go run ./cmd/gostat-demo seed -site $(DEMO_SITE) -days $(DEMO_DAYS) -sessions $(DEMO_SESSIONS) -include-today=$(DEMO_INCLUDE_TODAY)

test-data-reset:
	GOSTAT_DB_DSN='$(DEMO_DSN)' go run ./cmd/gostat-demo reset -site $(DEMO_SITE) -days $(DEMO_DAYS) -sessions $(DEMO_SESSIONS) -include-today=$(DEMO_INCLUDE_TODAY)

test-data-clean:
	GOSTAT_DB_DSN='$(DEMO_DSN)' go run ./cmd/gostat-demo clean -site $(DEMO_SITE)

test-data-status:
	GOSTAT_DB_DSN='$(DEMO_DSN)' go run ./cmd/gostat-demo status -site $(DEMO_SITE)

demo-up:
	$(DEMO_COMPOSE) up -d demo-db
	$(DEMO_COMPOSE) run --rm demo-seed

demo-down:
	$(DEMO_COMPOSE) down

