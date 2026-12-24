# VulnRAG — вспомогательные команды для работы со стеком.
# Перед первым запуском: cp .env.example .env (при необходимости).

COMPOSE ?= docker compose
DOCKER  ?= docker
GO      ?= go
NPM     ?= npm
WEB_DIR := web

# --- Пины supply-chain инструментов (Задача 5 плана CI/CD) ---
# Версии образов gitleaks/trivy фиксируются, чтобы скан в CI был воспроизводим
# и не «поплыл» из-за обновления :latest. Обновлять осознанно.
GITLEAKS_VERSION ?= v8.30.1
TRIVY_VERSION    ?= 0.77.0
# Образ, который сканирует `make scan-image` (в CI его собирает job `trivy`).
IMAGE ?= vulnrag-app:ci
# MIGRATE_URL передаётся в контейнер migrate через переменную DATABASE_URL,
# которую сервис migrate получает из compose (см. docker-compose.yml).

# Минимально допустимое суммарное покрытие, %. Понижать только осознанно —
# иначе деградация тестов остаётся незамеченной. Текущий факт. уровень ~72%.
COVER_MIN ?= 65

# $(call bin_or_run,<бинарь>,<модуль@версия>) — взять бинарь из PATH, а если его
# нет, запустить утилиту через `go run` (при первом запуске нужен доступ в сеть).
bin_or_run = $(if $(shell command -v $(1) 2>/dev/null),$(1),$(GO) run $(2))

GOLANGCI_LINT := $(call bin_or_run,golangci-lint,github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest)
GOSEC         := $(call bin_or_run,gosec,github.com/securego/gosec/v2/cmd/gosec@latest)
GOVULNCHECK   := $(call bin_or_run,govulncheck,golang.org/x/vuln/cmd/govulncheck@latest)

# Генератор серверного каркаса из OpenAPI. Версия пиннится жёстко (не через
# bin_or_run): результат генерации должен совпадать у всех и в CI, иначе
# `make gen-check` будет ложно падать из-за разной версии генератора.
OAPI_CODEGEN  := $(GO) run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.4.1

.PHONY: help up down build logs ps status reset migrate-up migrate-down ollama-models \
        run test test-integration test-api cover cover-html fmt fmt-check vet lint sec vuln tidy check \
        gen gen-check openapi-lint secrets scan-image \
        check-all web-install web-lint web-fmt-check web-build

## help — список команд (собирается из комментариев "##" в этом файле)
help:
	@grep -E '^## ' Makefile | sed 's/^## //'

## up — собрать и запустить весь стек в фоне
up:
	$(COMPOSE) up -d --build

## down — остановить стек (данные сохраняются)
down:
	$(COMPOSE) down

## build — пересобрать образы без запуска
build:
	$(COMPOSE) build

## logs — логи всех сервисов (Ctrl+C для выхода)
logs:
	$(COMPOSE) logs -f

## ps — статус контейнеров
ps:
	$(COMPOSE) ps

## status — статус контейнеров и healthcheck-цепочка
status: ps

## reset — остановить стек и удалить тома (postgres + модели ollama!)
reset:
	$(COMPOSE) down -v

## migrate-up — применить миграции вручную
migrate-up:
	$(COMPOSE) run --rm migrate

## migrate-down — откатить последнюю миграцию
migrate-down:
	$(COMPOSE) run --rm --entrypoint sh migrate -c 'migrate -path=/migrations -database="$$DATABASE_URL" down 1'

## ollama-models — список моделей в контейнере ollama
ollama-models:
	$(COMPOSE) exec ollama ollama list

## run — запустить Go-сервер локально
run:
	go run ./cmd/server/

## test — unit-тесты с детектором гонок (быстрые, без внешних сервисов)
## Подробный вывод: make test GOFLAGS=-v
test:
	$(GO) test -race -count=1 $(GOFLAGS) ./...

## cover — unit-тесты + покрытие всех пакетов, с порогом COVER_MIN
## -coverpkg включает пакеты, которые покрыты чужими тестами (handler → repository/config/...)
cover:
	$(GO) test -race -count=1 -covermode=atomic -coverprofile=coverage.out -coverpkg=./... ./...
	@total=$$($(GO) tool cover -func=coverage.out | awk '/^total:/ {gsub(/%/,"",$$NF); print $$NF}'); \
	echo "покрытие: $$total% (минимум $(COVER_MIN)%)"; \
	awk -v t="$$total" -v m="$(COVER_MIN)" 'BEGIN { exit !(t+0 >= m+0) }'

## cover-html — открыть HTML-отчёт по покрытию
cover-html: cover
	$(GO) tool cover -html=coverage.out

## fmt — отформатировать Go-код на месте
fmt:
	@gofmt -l -w $$(git ls-files '*.go')

## fmt-check — проверить форматирование без записи (используется в CI)
fmt-check:
	@unformatted=$$(gofmt -l $$(git ls-files '*.go')); \
	if [ -n "$$unformatted" ]; then echo "$$unformatted"; echo "нужно: make fmt"; exit 1; fi

## vet — статические проверки из тулчейна Go (printf-форматы, copylocks, ...)
vet:
	$(GO) vet ./...

## lint — golangci-lint по .golangci.yml
lint:
	$(GOLANGCI_LINT) run ./...

## sec — gosec: типовые проблемы безопасности
## G104 (непроверенная ошибка) исключён — её строже проверяет errcheck в make lint
sec:
	$(GOSEC) -quiet -exclude=G104 ./...

## vuln — govulncheck: известные CVE в зависимостях с учётом достижимости
vuln:
	$(GOVULNCHECK) ./...

## secrets — скан секретов в рабочем дереве через gitleaks (Docker, версия пиннится)
## Тот же конфиг (.gitleaks.toml) используется в CI (job `gitleaks`).
secrets:
	$(DOCKER) run --rm -v "$$(pwd):/repo" ghcr.io/gitleaks/gitleaks:$(GITLEAKS_VERSION) \
	  detect --source=/repo --no-git --config=/repo/.gitleaks.toml --redact --verbose

## scan-image — скан образа $(IMAGE) через Trivy (Docker, версия пиннится)
## Находки HIGH/CRITICAL дают ненулевой код возврата; в CI этот шаг неблокирующий.
## Образ должен быть собран заранее: docker build -t $(IMAGE) .
scan-image:
	$(DOCKER) run --rm \
	  -v /var/run/docker.sock:/var/run/docker.sock \
	  aquasec/trivy:$(TRIVY_VERSION) image \
	  --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 $(IMAGE)

## tidy — проверить, что go.mod/go.sum актуальны и подписи совпадают
tidy:
	$(GO) mod tidy -diff
	$(GO) mod verify

## gen — перегенерировать серверный каркас internal/handler/generated.go из api/openapi.yaml
gen:
	$(OAPI_CODEGEN) --config api/oapi-codegen.yaml -o internal/handler/generated.go api/openapi.yaml

## gen-check — проверить, что generated.go синхронен с api/openapi.yaml (вызывает CI)
gen-check:
	@set -e; \
	tmp=$$(mktemp); \
	trap 'rm -f "$$tmp"' EXIT; \
	$(OAPI_CODEGEN) --config api/oapi-codegen.yaml -o "$$tmp" api/openapi.yaml; \
	if ! diff -u internal/handler/generated.go "$$tmp"; then \
		echo ">>> internal/handler/generated.go разошёлся с api/openapi.yaml"; \
		echo ">>> выполни 'make gen' и закоммить результат"; \
		exit 1; \
	fi; \
	echo "generated.go синхронен с api/openapi.yaml"

## openapi-lint — валидация контракта api/openapi.yaml (Spectral через npx, нужен Node >=22)
openapi-lint:
	npx --yes @stoplight/spectral-cli@6.17.1 lint api/openapi.yaml

## web-install — установить зависимости SPA (Node >=20, как в web/Dockerfile)
web-install:
	cd $(WEB_DIR) && $(NPM) ci --no-audit --no-fund

## web-lint — ESLint по исходникам SPA
web-lint:
	cd $(WEB_DIR) && $(NPM) run lint

## web-fmt-check — проверить форматирование SPA (Prettier, без записи)
web-fmt-check:
	cd $(WEB_DIR) && $(NPM) run format:check

## web-build — типы + прод-сборка SPA
web-build:
	cd $(WEB_DIR) && $(NPM) run build

## check — проверки Go-кода, его же вызывает CI
## Web-проверки (web-fmt-check, web-lint) требуют Node >=20 и вынесены в check-all,
## чтобы make check не падал на машинах без современного Node.
check: fmt-check vet lint tidy test

## check-all — Go-проверки + линт и форматирование SPA (нужен Node >=20 в PATH)
check-all: check web-fmt-check web-lint

## test-integration — self-contained интеграционные тесты: реальный HTTP-стек, БД
## и логика старта (bootstrap.InitVulnlist / VerifyEmbeddingDimension). Ollama
## заменён HTTP-стабом. PostgreSQL поднимается автоматически через testcontainers
## и удаляется после завершения тестов. Модели не скачиваются. Годится для PR-CI.
test-integration:
	$(GO) test -tags integration -race -count=1 $(GOFLAGS) ./tests/integration/

## test-api — e2e-тесты против полностью запущенного стека с реальной Ollama: сначала make up
test-api:
	$(GO) test -tags e2e -race -count=1 $(GOFLAGS) ./tests/
