# Гоzon - Интернет-магазин с микросервисной архитектурой

## Обзор

Проект представляет собой интернет-магазин "Гоzон" с асинхронным межсервисным взаимодействием

## Архитектура

Система состоит из следующих микросервисов:

- **API Gateway** (порт 8080) - Входная точка для всех запросов
- **Orders Service** (порт 8081) - Управление заказами
- **Payments Service** (порт 8082) - Управление платежами и счетами
- **Frontend** (порт 3000) - Веб-интерфейс для взаимодействия с системой
- **PostgreSQL** - База данных
- **RabbitMQ** - Очередь сообщений для асинхронного взаимодействия

## Паттерны проектирования

### Transactional Outbox
Используется в Orders Service и Payments Service для гарантированной доставки сообщений.

### Transactional Inbox
Используется в Payments Service для идемпотентной обработки входящих сообщений.

### Exactly-Once Semantics
Обеспечивается через идемпотентную обработку и атомарные операции со счетчиком баланса.

## Запуск системы

### Требования
- Docker
- Docker Compose

### Запуск
```bash
docker-compose up -d
```

Система будет доступна по следующим адресам:
- Frontend: http://localhost:3000
- API Gateway: http://localhost:8080
- RabbitMQ Management: http://localhost:15672 (guest/guest)

## API Documentation

### Payments Service

#### Создание счета
```http
POST /api/payments/accounts
Content-Type: application/json

{
    "user_id": "user1"
}
```

#### Пополнение счета
```http
POST /api/payments/accounts/topup
Content-Type: application/json

{
    "user_id": "user1",
    "amount": 1000
}
```

#### Получение баланса
```http
GET /api/payments/accounts/{user_id}
```

### Orders Service

#### Создание заказа
```http
POST /api/orders
Content-Type: application/json

{
    "user_id": "user1",
    "amount": 500,
    "description": "Новый ноутбук"
}
```

#### Получение списка заказов
```http
GET /api/orders?user_id=user1
```

#### Получение статуса заказа
```http
GET /api/orders/{order_id}?user_id=user1
```

## Процесс создания заказа и оплаты

1. Пользователь создает заказ через API Gateway
2. Orders Service создает заказ и запись в outbox таблице в одной транзакции
3. Orders Service асинхронно отправляет сообщение в RabbitMQ
4. Payments Service получает сообщение и сохраняет в inbox таблицу
5. Payments Service обрабатывает платеж:
   - Проверяет существование счета
   - Проверяет достаточность средств
   - Списывает деньги атомарной операцией
6. Payments Service отправляет результат оплаты в RabbitMQ
7. Orders Service обновляет статус заказа на основе результата оплаты

## Структура проекта

```
homework/hw4/
├── cmd/
│   ├── gateway/           # API Gateway
│   ├── orders-service/    # Orders Service
│   ├── payments-service/  # Payments Service
│   └── frontend/          # Frontend приложение
├── internal/
│   ├── db/               # Работа с базой данных
│   ├── mq/               # Работа с очередью сообщений
│   ├── models/           # Модели данных
│   └── services/         # Бизнес-логика сервисов
├── docs/
│   └── postman-collection.json  # Postman коллекция
├── docker-compose.yml    # Docker Compose конфигурация
├── Dockerfile.*          # Dockerfile для каждого сервиса
└── README.md            # Этот файл
```

## Тестирование

### Postman Collection
Импортируйте файл `docs/postman-collection.json` в Postman для тестирования API.

### Пример сценария
1. Создайте счет для пользователя:
   ```bash
   curl -X POST http://localhost:8080/api/payments/accounts \
     -H "Content-Type: application/json" \
     -d '{"user_id": "user1"}'
   ```

2. Пополните счет:
   ```bash
   curl -X POST http://localhost:8080/api/payments/accounts/topup \
     -H "Content-Type: application/json" \
     -d '{"user_id": "user1", "amount": 1000}'
   ```

3. Создайте заказ:
   ```bash
   curl -X POST http://localhost:8080/api/orders \
     -H "Content-Type: application/json" \
     -d '{"user_id": "user1", "amount": 500, "description": "Ноутбук"}'
   ```

4. Проверьте статус заказа через несколько секунд:
   ```bash
   curl "http://localhost:8080/api/orders/{order_id}?user_id=user1"
   ```

## Мониторинг

- **RabbitMQ Management**: http://localhost:15672
- **Логи сервисов**: Доступны через `docker-compose logs [service-name]`

## Дополнительные возможности

Реализован веб-интерфейс по адресу http://localhost:3000 с возможностью:
- Создания заказов
- Управления счетами
- Просмотра истории заказов
- Мониторинга статусов в реальном времени