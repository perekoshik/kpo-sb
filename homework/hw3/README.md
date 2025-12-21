# Антиплагиат (Домашняя работа №3)

Система состоит из набора микросервисов на Go, которые синхронно взаимодействуют друг с другом через HTTP. Решение закрывает требования задания: прием и хранение работ, анализ на заимствования, выдача отчетов, контейнеризация и документация. Функция облака слов не реализована по условию.

## Архитектура
- **API Gateway (порт 8080)** — единственная точка входа для клиентов. Принимает загрузки файлов, отправляет их в File Storing Service, запускает анализ через File Analysis Service и агрегирует ответы. Также предоставляет проксирующие endpoint'ы для получения отчетов и файлов.
- **File Storing Service (порт 8081)** — принимает multipart-запросы, сохраняет бинарные файлы на диск, создает записи о сдачах в таблице `submissions`, отдает файлы и метаданные.
- **File Analysis Service (порт 8082)** — формирует отчеты в таблице `reports`, определяет факт плагиата, выдает агрегированную аналитику по конкретной контрольной работе.
- **PostgreSQL (порт 5432 внутри сети)** — общее хранилище данных для обоих бизнес-сервисов. Схема создается автоматически при старте сервисов.

Каждый сервис разворачивается в отдельном контейнере. Все взаимодействия между микросервисами синхронные и идут через HTTP. Gateway обрабатывает ошибки: если один из сервисов недоступен, клиент получает код 502 и текст ошибки либо 202 при временной недоступности анализа.

## Схема данных
`submissions`
- `id UUID` — идентификатор сдачи.
- `student_id TEXT` — кто отправил работу.
- `assignment_id TEXT` — номер/код контрольной работы.
- `file_name TEXT` и `file_path TEXT` — информация о сохраненном файле.
- `content_hash TEXT` — SHA-256 хеш содержимого.
- `submitted_at TIMESTAMPTZ` — время передачи.

`reports`
- `id UUID` — идентификатор отчета.
- `submission_id UUID UNIQUE` — связь со сдачей.
- `assignment_id TEXT` — для удобства выборок.
- `status TEXT` — текущий статус (в решении всегда `completed`).
- `plagiarism BOOLEAN` и `plagiarized_submission_id UUID NULL` — результат проверки и ссылка на более раннюю работу, если найдена.
- `details TEXT`, `created_at TIMESTAMPTZ`.

## Алгоритм выявления плагиата
1. File Storing Service вычисляет SHA-256 хеш файла при сохранении и записывает его в `submissions`.
2. File Analysis Service ищет более раннюю сдачу (`submitted_at` меньше) с тем же `assignment_id` и `content_hash`, отправленную другим студентом.
3. Если такая запись найдена — флаг `plagiarism=true`, в отчет добавляется `plagiarized_submission_id` и текстовое пояснение.
4. Если совпадений нет, отчет фиксируется как уникальная работа.

Алгоритм описан также в разделе «Документация» ниже.

## Пользовательские сценарии
### Отправка работы студентом
1. Клиент отправляет `POST /api/submissions` (multipart/form-data) с полями `student_id`, `assignment_id` и файлом.
2. Gateway пересылает запрос в File Storing Service, который сохраняет файл и метаданные.
3. Gateway синхронно вызывает File Analysis Service для формирования отчета. Если анализ временно недоступен, клиент видит `202 Accepted` и может запросить отчет позже.

### Аналитика преподавателя
1. Клиент вызывает `GET /api/assignments/{assignmentId}/reports` и получает список всех сдач с отчетами.
2. Дополнительно можно запросить `GET /api/reports/{submissionId}` для конкретной работы или скачать сам файл через `GET /api/submissions/{id}/file`.

## Переменные окружения
| Сервис | Обязательные переменные |
| --- | --- |
| Gateway | `FILE_SERVICE_URL`, `ANALYSIS_SERVICE_URL`, опционально `PORT` |
| File Storing Service | `DATABASE_URL`, опционально `PORT`, `STORAGE_PATH` |
| File Analysis Service | `DATABASE_URL`, опционально `PORT` |

Все значения задаются в `docker-compose.yml`. Вне контейнеров можно указать свои.

## Запуск
### Docker Compose
```bash
docker compose up --build
```
Система поднимется с томами `db-data` (PostgreSQL) и `file-data` (загруженные файлы). Gateway будет доступен на `http://localhost:8080`.

### Локальный запуск (Go)
```bash
export DATABASE_URL=postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable
export STORAGE_PATH=./storage
export FILE_SERVICE_URL=http://localhost:8081
export ANALYSIS_SERVICE_URL=http://localhost:8082

# В отдельных терминалах
GOCACHE=/tmp/gocache go run ./cmd/file-service
GOCACHE=/tmp/gocache go run ./cmd/analysis-service
GOCACHE=/tmp/gocache go run ./cmd/gateway
```

### Тесты
```bash
GOCACHE=/tmp/gocache go test ./...
```

## Документация API
Файл OpenAPI находится по пути `docs/openapi.yaml`. Его можно импортировать в Postman или Swagger UI. Основные запросы:
- `POST /api/submissions` — загрузка работы.
- `GET /api/submissions/{id}` — метаданные работы.
- `GET /api/submissions/{id}/file` — скачивание файла.
- `GET /api/assignments/{assignmentId}/reports` — аналитика по контрольной работе.
- `GET /api/reports/{submissionId}` — отчет по конкретной сдаче.

Пример загрузки с помощью `curl`:
```bash
curl -F "student_id=ivanov" -F "assignment_id=hw3" -F "file=@report.pdf" http://localhost:8080/api/submissions
```

Пример получения аналитики:
```bash
curl http://localhost:8080/api/assignments/hw3/reports
```

## Обработка отказов
- Если File Storing Service или Analysis Service недоступны, Gateway возвращает 502 и текст ошибки.
- При временной недоступности анализа Gateway сохраняет сдачу и отвечает 202 с полем `analysis_error`. Отчет можно запросить позднее.

## Файлы в репозитории
- `cmd/*` — исходный код сервисов.
- `docker-compose.yml`, `Dockerfile.*` — контейнеризация.
- `docs/openapi.yaml` — описание API.
- `README.md` — текущий файл с архитектурой и инструкциями.
