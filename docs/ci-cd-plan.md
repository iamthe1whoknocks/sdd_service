# VulnRAG — план реализации CI/CD

> Статус: **черновик к реализации**
> Назначение: пошаговый план достройки существующего CI ([`.github/workflows/ci.yml`](../.github/workflows/ci.yml)) до полноценного CI/CD и закрытия пробелов проекта.
> Контекст: [`docker-compose.yml`](../docker-compose.yml), [`docs/spec.md`](spec.md), [`README.md`](../README.md), [`Makefile`](../Makefile), [`Dockerfile`](../Dockerfile), [`web/Dockerfile`](../web/Dockerfile), [`.golangci.yml`](../.golangci.yml).
> Формат работы: этот документ — единый источник задач для реализации в отдельной сессии.

---

## 1. Цель и предпосылки

### 1.1. Что уже есть

В репозитории уже существует CI — [`.github/workflows/ci.yml`](../.github/workflows/ci.yml) с тремя job'ами:

| Job | Что делает | Ссылка |
|---|---|---|
| `quality` | fmt-check, vet, lint, tidy, sec, cover | [`ci.yml`](../.github/workflows/ci.yml:11) |
| `web-quality` | format, lint, build SPA | [`ci.yml`](../.github/workflows/ci.yml:52) |
| `vulncheck` | govulncheck, `continue-on-error: true` | [`ci.yml`](../.github/workflows/ci.yml:81) |

Вспомогательные цели — в [`Makefile`](../Makefile:1), в т.ч. `check` ([`Makefile`](../Makefile:139)) и `cover` ([`Makefile`](../Makefile:81)).

### 1.2. Пробелы, которые закрывает этот план

1. **Нет проверки интеграции** — тесты [`tests/api_test.go`](../tests/api_test.go:1) (тег `integration`) и [`tests/integration/`](../tests/integration/main_test.go:1) в CI не запускаются.
2. **Нет сборки/публикации артефактов** — образы не собираются и не публикуются в CI.
3. **Нет стадии доставки (CD)** — деплой отсутствует как таковой.
4. **Нет supply-chain проверок** — скан образа, секретов, подпись, SBOM.
5. **Нет проверки дрейфа сгенерированного кода** — [`internal/handler/generated.go`](../internal/handler/generated.go:1) может разойтись с [`api/openapi.yaml`](../api/openapi.yaml:1).
6. **Нет явного `typecheck` фронтенда** — ошибки типов всплывают только на этапе [`web/Dockerfile`](../web/Dockerfile:13).

### 1.3. Принципы

- **CI собирает образ один раз**, CD «промоутит» его между окружениями **по digest** (в прод — байт-в-байт тот же артефакт).
- **Пиннинг версий**: Go-тулчейн из [`go.mod`](../go.mod:3) (`go 1.26.0`), версии образов и линтера.
- **Осознанная политика по CVE**: `govulncheck` остаётся неблокирующим, пока не устранён долг из [`docs/spec.md`](spec.md:305).

---

## 2. Архитектура пайплайна (целевая)

```mermaid
flowchart TB
    subgraph CI["CI — на каждый push/PR"]
        direction TB
        A[Триггеры и concurrency] --> B[Static Analysis]
        B --> C[Security and Supply Chain]
        C --> D[Unit + Coverage Gate]
        D --> E[Contract / Codegen drift]
        E --> F[Frontend quality]
        F --> G[Integration tests docker-compose.ci.yml + OLLAMA_MOCK]
        G --> H[Docker build + smoke test]
        H --> I[Артефакты coverage SBOM образы-кандидаты]
    end

    subgraph CD["CD — на тег v* / merge в main"]
        direction TB
        J[Build and Push в GHCR semver + sha + digest] --> K[Sign attest SBOM]
        K --> L[Deploy staging docker compose + migrate]
        L --> M[Post-deploy smoke / health]
        M --> N{Approval}
        N -->|да| O[Deploy prod]
        O --> P[Post-deploy проверки + rollback]
    end

    I -.промоушен тех же образов.-> J
```

---

## 3. Решения, которые нужно подтвердить ДО старта

Эти параметры влияют на реализацию — зафиксировать ответы в начале сессии.

- [ ] **Целевое окружение CD**: один хост/VM по SSH (`docker compose`) — по умолчанию; либо K8s; либо облако.
- [ ] **Платформа CI**: GitHub Actions (по факту уже используется) — подтвердить.
- [ ] **Реестр образов**: GHCR (по умолчанию) / Docker Hub / приватный.
- [ ] **Параметр размерности эмбеддингов для CI**: ввести `EMBED_DIM` (или CI-миграцию), т.к. `all-minilm` даёт dim=384, а схема — `vector(768)` (см. задачу 4).
- [ ] **Политика по CVE**: срок/условие, когда `vulncheck` станет блокирующим.
- [ ] **Хранение секретов**: GitHub Secrets / Environments.

---

## 4. Задачи по реализации (упорядочено)

### Фаза 1 — Быстрые улучшения существующего CI

#### Задача 1. Триггеры, concurrency, кэш
- [ ] В [`.github/workflows/ci.yml`](../.github/workflows/ci.yml:3) добавить блок `concurrency` c `group: ${{ github.workflow }}-${{ github.ref }}` и `cancel-in-progress: true`.
- [ ] Подтвердить `cache-dependency-path: go.sum` для Go ([`ci.yml`](../.github/workflows/ci.yml:19)) и `web/package-lock.json` для npm ([`ci.yml`](../.github/workflows/ci.yml:64)).
- **Зачем:** отмена устаревших прогонов в одном PR, быстрый фидбек.
- **Критерий готовности:** повторный push в тот же PR отменяет предыдущий прогон.

#### Задача 2. Разбить static analysis на отдельные шаги
- [ ] В job `quality` выделить шаги: `fmt-check`, `vet`, `lint`, `tidy` (сейчас часть идёт вперемешку, [`ci.yml`](../.github/workflows/ci.yml:27)).
- [ ] Оставить пиннинг линтера `@v2.4.0` ([`ci.yml`](../.github/workflows/ci.yml:24)).
- **Зачем:** в UI GitHub видно, какой именно шаг упал.
- **Критерий готовности:** каждый шаг — отдельный `- name:` в job.

#### Задача 3. Явный typecheck фронтенда
- [ ] В job `web-quality` ([`ci.yml`](../.github/workflows/ci.yml:52)) добавить шаг `npm run typecheck` (скрипт есть в [`web/package.json`](../web/package.json:14)) **перед** `npm run build`.
- **Зачем:** ошибки типов ловятся в PR, а не при сборке [`web/Dockerfile`](../web/Dockerfile:13).
- **Критерий готовности:** шаг `typecheck` присутствует и блокирует job.

### Фаза 2 — Проверка контракта и безопасность

#### Задача 4. Codegen drift + валидация OpenAPI
- [ ] Добавить job, который генерирует серверный каркас `oapi-codegen -generate echo-server` из [`api/openapi.yaml`](../api/openapi.yaml:1) и сравнивает с [`internal/handler/generated.go`](../internal/handler/generated.go:1) через `git diff --exit-code`.
- [ ] Добавить валидацию самого контракта (spectral).
- [ ] Зафиксировать в [`Makefile`](../Makefile:1) цель, например `gen-check`, чтобы шаг CI вызывал `make gen-check`.
- **Зачем:** [`docs/spec.md`](spec.md:53) объявляет OpenAPI единственным источником истины.
- **Критерий готовности:** PR, меняющий контракт без перегенерации, падает.

#### Задача 5. Supply-chain проверки
- [x] Оставить `make sec` (gosec, [`Makefile`](../Makefile:125)) блокирующим — job `quality`.
- [x] Оставить `make vuln` (govulncheck, [`Makefile`](../Makefile:129)) неблокирующим — job `vulncheck` ([`ci.yml`](../.github/workflows/ci.yml:158)).
- [x] Добавить скан секретов (gitleaks) отдельным job'ом `gitleaks` (блокирующий): конфиг [`.gitleaks.toml`](../.gitleaks.toml:1), цель `make secrets` ([`Makefile`](../Makefile:134), job [`ci.yml`](../.github/workflows/ci.yml:176)).
- [x] Добавить скан образа (Trivy) отдельным job'ом `trivy` (неблокирующий): цель `make scan-image` ([`Makefile`](../Makefile:141), job [`ci.yml`](../.github/workflows/ci.yml:189)).
- **Зачем:** защита от коммита секретов и уязвимостей в базовых слоях alpine.
- **Критерий готовности:** job'ы gitleaks и trivy присутствуют; trivy — неблокирующий на первом этапе. ✅ Выполнено.

### Фаза 3 — Интеграционные тесты (ключевой пробел)

> **Решение (2026-12-23):** реализован self-contained подход на **testcontainers + HTTP-стаб Ollama**
> ([`tests/integration/`](../tests/integration/main_test.go:1)), а не `docker-compose.ci.yml` с реальными
> мини-моделями. PostgreSQL+pgvector поднимается самими тестами, Ollama заменён in-process стабом,
> модели не скачиваются, job `integration` ([`ci.yml`](../.github/workflows/ci.yml:126)) запускает
> `make test-integration`. Задачи 6–7 ниже **сняты** как неактуальные для этого подхода.

#### Задача 6. `docker-compose.ci.yml` (снято — заменено на testcontainers)
- [ ] Создать `docker-compose.ci.yml` (override к [`docker-compose.yml`](../docker-compose.yml:1)):
  - сервисы `postgres`, `migrate`, `app`, `ollama` без `web`;
  - крошечные модели: `all-minilm` (эмбеддинги, dim=384) и `qwen2.5:0.5b` (генерация) — из TODO [`docs/spec.md`](spec.md:304);
  - включить `OLLAMA_MOCK=1` для `app`.
- [ ] Убедиться, что `migrate` ([`docker-compose.yml`](../docker-compose.yml:32)) применяет CI-миграцию под dim=384 (см. задачу 7).
- **Зачем:** поднять стек в CI без 2.5 ГБ моделей и без реальной генерации.
- **Критерий готовности:** `docker compose -f docker-compose.yml -f docker-compose.ci.yml up -d --wait` поднимает healthy-стек.

#### Задача 7. Параметр размерности эмбеддингов (ловушка dim=384 vs 768)
- [ ] Ввести переменную окружения `EMBED_DIM` (прочитать в [`internal/config/config.go`](../internal/config/config.go:1) или в [`cmd/server/main.go`](../cmd/server/main.go:79)).
- [ ] Заменить хардкод `verifyEmbeddingDimension(..., 768, ...)` ([`cmd/server/main.go`](../cmd/server/main.go:79)) на значение из конфигурации (default 768).
- [ ] В CI-override использовать dim=384 и соответствующую миграцию/override для `vector(384)`.
- **Зачем:** при несовпадении dim [`main.go`](../cmd/server/main.go:79) роняет процесс на старте — CI не поднимется.
- **Критерий готовности:** стек в CI поднимается с `all-minilm`, прод остаётся на 768.

#### Задача 8. Job интеграционных тестов
- [ ] Добавить job `integration` в [`.github/workflows/ci.yml`](../.github/workflows/ci.yml):
  1. `docker compose -f docker-compose.yml -f docker-compose.ci.yml up -d --wait`;
  2. `make test-api` ([`Makefile`](../Makefile:142)) — прогон [`tests/api_test.go`](../tests/api_test.go:1);
  3. прогон [`tests/integration/`](../tests/integration/main_test.go:1);
  4. `docker compose ... down -v` (всегда, `if: always()`).
- **Зачем:** сквозная проверка контракта (200/422/413/504, UUID, 1–5 источников) через pgvector + Ollama.
- **Критерий готовности:** job зелёный; падает при регрессии миграций/интеграции.

### Фаза 4 — Сборка образов

#### Задача 9. Docker build + smoke test
- [ ] Добавить job сборки [`Dockerfile`](../Dockerfile:1) и [`web/Dockerfile`](../web/Dockerfile:1) без push.
- [ ] Smoke-проверка: поднять `app` и запросить `GET /health` → `{"status":"ok"}`.
- **Зачем:** убедиться в валидности многостадийной сборки и копирования [`vullist.xlsx`](../vullist.xlsx).
- **Критерий готовности:** образы собираются, `/health` отвечает `ok`.

#### Задача 10. Артефакты CI
- [ ] `actions/upload-artifact`: `coverage.out` + HTML-отчёт покрытия.
- [ ] SBOM (Syft) → артефакт.
- [ ] Отчёт govulncheck → артефакт.
- **Зачем:** аудит и разбор падений; прослеживаемость «коммит → SBOM → CVE».
- **Критерий готовности:** артефакты скачиваются из UI прогона.

### Фаза 5 — CD: сборка и публикация

#### Задача 11. Build & Push в GHCR
- [ ] Создать workflow `cd.yml` с триггером на тег `v*` и/или merge в `main`.
- [ ] `docker/build-push-action` с `cache-from/to: type=gha`.
- [ ] Теги образа: `<semver>`, `sha-<short>`, `latest`, обязательно публиковать **digest**.
- **Зачем:** артефакт вне раннера, неизменяемые образы.
- **Критерий готовности:** образы в GHCR с digest.

#### Задача 12. Подпись и аттестация
- [ ] `cosign sign` + attestation (SBOM/provenance, SLSA).
- **Зачем:** проверяемое происхождение образа.
- **Критерий готовности:** `cosign verify` проходит для опубликованного образа.

### Фаза 6 — CD: доставка

#### Задача 13. Deploy staging
- [ ] На целевом хосте: `docker compose pull` + `up -d` из GHCR.
- [ ] Учесть, что `migrate` ([`docker-compose.yml`](../docker-compose.yml:32)) применяет миграции как one-shot, а [`app`](../docker-compose.yml:99) ждёт `service_completed_successfully`.
- **Зачем:** предсказуемый порядок postgres → migrate → app → web ([`docker-compose.yml`](../docker-compose.yml:5)).
- **Критерий готовности:** staging поднят на опубликованных образах.

#### Задача 14. Post-deploy smoke / health gating
- [ ] Проверка `GET /health` после деплоя.
- [ ] Короткий контрактный прогон с `TEST_API_URL` (см. [`tests/api_test.go`](../tests/api_test.go:24)).
- [ ] Автоматический откат при неуспехе.
- **Критерий готовности:** неуспешный smoke откатывает деплой.

#### Задача 15. Промоушен в prod (approval)
- [ ] GitHub Environments `staging` → `prod` с ручным аппрувом.
- [ ] Деплой **по digest**, идентичному staging.
- **Критерий готовности:** прод требует аппрува; digest совпадает со staging.

#### Задача 16. Rollback и уведомления
- [ ] Хранить предыдущий digest; откат = `up -d` с прежним digest.
- [ ] Проверить down-миграции: [`migrations/0001_init.down.sql`](../migrations/0001_init.down.sql:1), [`migrations/0002_unique_document_title.down.sql`](../migrations/0002_unique_document_title.down.sql:1).
- [ ] Уведомления (Slack/Telegram/email) о результате CI и CD.
- **Критерий готовности:** откат выполняется командой; уведомление приходит.

---

## 5. Сквозные решения

| Тема | Решение | Зачем / что даёт |
|---|---|---|
| Кэш | Go modules, npm, Docker layer cache (`type=gha`) | Ускорение прогонов |
| Параллелизм | `quality`, `web-quality`, `vulncheck`, `integration` независимы | Быстрый фидбек |
| Секреты | GitHub Secrets / Environments, не в логах | Безопасность (TODO secure-by-default в [`docs/spec.md`](spec.md:303)) |
| Воспроизводимость | Пиннинг Go-тулчейна и образов (digest) | Совпадение CI/прод-сборки |
| Обновления зависимостей | Dependabot/Renovate (gomod + npm + actions) | Устранить долг по CVE из [`docs/spec.md`](spec.md:305) |
| Branch protection | Обязательные checks: `quality`, `web-quality`, `integration` | Нельзя смёржить сломанный код |
| Scheduled | Ночной `govulncheck` + Trivy по расписанию | Ловить новые CVE без изменений в коде |

---

## 6. Порядок внедрения

```mermaid
flowchart LR
    P1[1 Integration tests compose.ci + mock] --> P2[2 Codegen drift + OpenAPI validate]
    P2 --> P3[3 typecheck + Trivy + gitleaks]
    P3 --> P4[4 Docker build + smoke]
    P4 --> P5[5 CD GHCR + staging]
    P5 --> P6[6 Sign + prod approval + scheduled scan]
```

Начинать с **интеграционных тестов** (Фаза 3) — единственный реально отсутствующий блок, даёт наибольшую ценность. CD внедрять постепенно: сначала публикация образов в GHCR, затем автоматический деплой.

---

## 7. Итоговый чеклист пайплайна

**CI (на PR/push):**
1. [ ] Триггеры + `concurrency` + кэш тулчейнов
2. [ ] `fmt-check`, `vet`, `lint`, `tidy` (static analysis)
3. [ ] `sec` (gosec) — блокирующий; `vuln` (govulncheck) — неблокирующий
4. [x] Секрет-скан (gitleaks), скан образа (Trivy)
5. [ ] `cover` + coverage gate (`COVER_MIN`) + summary
6. [ ] Codegen drift: OpenAPI → `generated.go` + валидация контракта
7. [ ] Frontend: format, lint, **typecheck**, build
8. [ ] Integration: `docker-compose.ci.yml` + `OLLAMA_MOCK` + `make test-api`
9. [ ] Docker build + smoke (`/health`)
10. [ ] Артефакты: coverage, SBOM, CVE-отчёт

**CD (на тег/merge в main):**
1. [ ] Build & push образов в GHCR (semver + sha + digest)
2. [ ] Подпись/аттестация (cosign, SBOM, provenance)
3. [ ] Deploy staging + `migrate`
4. [ ] Post-deploy smoke/health
5. [ ] Approval → Deploy prod **по digest**
6. [ ] Rollback-план + уведомления

---

## 8. Файлы, которые будут созданы/изменены

| Файл | Действие |
|---|---|
| [`.github/workflows/ci.yml`](../.github/workflows/ci.yml) | Изменить: concurrency, новые job'ы (codegen, gitleaks, trivy, integration, docker build) |
| `.gitleaks.toml` | Создать: конфиг скана секретов (extends default rules + allowlist) |
| `.github/workflows/cd.yml` | Создать: build/push/sign/deploy |
| `docker-compose.ci.yml` | Создать: override для CI (мини-модели, `OLLAMA_MOCK`) |
| [`internal/config/config.go`](../internal/config/config.go) | Изменить: добавить `EMBED_DIM` |
| [`cmd/server/main.go`](../cmd/server/main.go) | Изменить: использовать `EMBED_DIM` вместо хардкода 768 |
| [`Makefile`](../Makefile) | Изменить: цель `gen-check`, цели `secrets`/`scan-image` и пины версий supply-chain |
| `migrations/` | Возможно: CI-миграция под `vector(384)` |
| `README.md`, [`docs/spec.md`](spec.md) | Обновить: описание пайплайна |

---

## История изменений

| Версия | Дата | Изменение |
|---|---|---|
| 0.1.0 | 2026-12-16 | Первая версия плана реализации CI/CD |
| 0.2.0 | 2026-12-19 | Реализованы Задачи 1, 3, 4. CI: добавлен блок `concurrency` (отмена устаревших прогонов в одном ref); в `web-quality` — отдельный шаг `typecheck` перед сборкой; новый job `codegen` — drift-проверка `make gen-check` (пин `oapi-codegen@v2.4.1`, конфиг `api/oapi-codegen.yaml`) + валидация контракта Spectral (`.spectral.yaml`, неблокирующая на первом этапе). `internal/handler/generated.go` мигрирован на `oapi-codegen/v2`. Интеграционные тесты (Фаза 3) уже присутствуют в CI |
| 0.3.0 | 2026-12-19 | Реализована Задача 5 (Supply-chain). Новый job `gitleaks` — скан секретов (блокирующий), конфиг `.gitleaks.toml`, цель `make secrets`. Новый job `trivy` — скан собранного образа приложения (неблокирующий, `continue-on-error`), цель `make scan-image`. Пины версий: `gitleaks v8.30.1`, `trivy 0.77.0`. `make sec` (gosec) остаётся блокирующим, `make vuln` (govulncheck) — неблокирующим |
| 0.4.0 | 2026-12-23 | Фаза 3 закрыта подходом **testcontainers + HTTP-стаб Ollama** (без реальных моделей). Логика старта вынесена из [`cmd/server/main.go`](../cmd/server/main.go:1) в `internal/bootstrap` (`InitVulnlist` с путём-параметром, `VerifyEmbeddingDimension`) и покрыта интеграционно в `tests/integration/startup_test.go`. Job `integration` очищен от `services: postgres` и неиспользуемого `TEST_DATABASE_URL` и переведён на `make test-integration`. Задачи 6–7 (`docker-compose.ci.yml`, `EMBED_DIM`) сняты |
