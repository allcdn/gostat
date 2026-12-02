COMPOSE := docker compose --env-file .env -f deploy/docker-compose.yml

.PHONY: fmt test test-race vet build run integration up down logs backup restore test-data test-data-reset test-data-clean test-data-status demo-up demo-down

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
	sh scripts/backup.sh

restore:
	test -n "$(FILE)" || (echo "usage: make restore FILE=backup.sql.gz" >&2; exit 1)
	CONFIRM_RESTORE=yes sh scripts/restore.sh "$(FILE)"

DEMO_DSN ?= gostat:gostat@tcp(127.0.0.1:13306)/gostat?parseTime=true&loc=UTC&charset=utf8mb4
DEMO_SITE ?= 1
DEMO_DAYS ?= 35
DEMO_SESSIONS ?= 720
DEMO_INCLUDE_TODAY ?= true

test-data:
	GOSTAT_DB_DSN='$(DEMO_DSN)' go run ./cmd/gostat-demo seed -site $(DEMO_SITE) -days $(DEMO_DAYS) -sessions $(DEMO_SESSIONS) -include-today=$(DEMO_INCLUDE_TODAY)

test-data-reset:
	GOSTAT_DB_DSN='$(DEMO_DSN)' go run ./cmd/gostat-demo clean -site $(DEMO_SITE)
	GOSTAT_DB_DSN='$(DEMO_DSN)' go run ./cmd/gostat-demo seed -site $(DEMO_SITE) -days $(DEMO_DAYS) -sessions $(DEMO_SESSIONS) -include-today=$(DEMO_INCLUDE_TODAY)

test-data-clean:
	GOSTAT_DB_DSN='$(DEMO_DSN)' go run ./cmd/gostat-demo clean -site $(DEMO_SITE)

test-data-status:
	GOSTAT_DB_DSN='$(DEMO_DSN)' go run ./cmd/gostat-demo status -site $(DEMO_SITE)

demo-up:
	MARIADB_PASSWORD=$(MARIADB_PASSWORD) MARIADB_ROOT_PASSWORD=$(MARIADB_ROOT_PASSWORD) GOSTAT_SESSION_SECRET=$(GOSTAT_SESSION_SECRET) GOSTAT_IP_HMAC_SECRET=$(GOSTAT_IP_HMAC_SECRET) GOSTAT_ADMIN_PASSWORD=$(GOSTAT_ADMIN_PASSWORD) GOSTAT_METRICS_TOKEN=$(GOSTAT_METRICS_TOKEN) docker compose --env-file /dev/null -f deploy/docker-compose.yml --profile demo up -d demo-db
	MARIADB_PASSWORD=$(MARIADB_PASSWORD) MARIADB_ROOT_PASSWORD=$(MARIADB_ROOT_PASSWORD) GOSTAT_SESSION_SECRET=$(GOSTAT_SESSION_SECRET) GOSTAT_IP_HMAC_SECRET=$(GOSTAT_IP_HMAC_SECRET) GOSTAT_ADMIN_PASSWORD=$(GOSTAT_ADMIN_PASSWORD) GOSTAT_METRICS_TOKEN=$(GOSTAT_METRICS_TOKEN) docker compose --env-file /dev/null -f deploy/docker-compose.yml --profile demo run --rm demo-seed

demo-down:
	docker compose --env-file /dev/null -f deploy/docker-compose.yml --profile demo down

