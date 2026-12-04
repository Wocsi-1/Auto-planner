# Auto Planner — Автопланировщик задач

Бэкенд-сервис для автоматического планирования задач по свободным окнам. Пользователь указывает: что сделать, к какому сроку и сколько это займёт. Сервис сам расставляет задачи по календарю, режет большие задачи на блоки, учитывает занятое время и предупреждает, если не всё помещается до дедлайна.

## Возможности

- **Автопланирование**: задачи раскладываются по приоритету и сроку в свободные окна
- **Нарезка задач**: большие задачи делятся на блоки (по умолчанию máx 120 мин, мин 30 мин, перерыв 10 мин)
- **Честные предупреждения**: если задача не помещается до дедлайна — пишет, чего не хватает
- **Перестройка**: уже сделанное не планируется заново, остаток переносится вперёд
- **Группы**: поиск общего свободного времени для нескольких человек (приватность — только окна, не задачи)
- **Экспорт**: план в CSV

## Требования

- Go 1.23+
- SQLite (используется纯 Go драйвер `modernc.org/sqlite` — без CGO)

## Быстрый старт

```bash
# Клонирование
git clone <repo>
cd auto-planner

# Зависимости
go mod tidy

# Запуск (переменные окружения опциональны)
DB_PATH=planner.db PORT=8080 go run ./cmd/server
```

Сервер поднимется на `http://localhost:8080`.

### Переменные окружения
 
| Переменная | По умолчанию | Описание |
|------------|--------------|----------|
| `DB_PATH` | `planner.db` | Путь к файлу SQLite |
| `PORT` | `8080` | Порт HTTP-сервера |

## Архитектура

```
internal/
├── models/      # Доменные модели, DTO, ошибки
├── storage/     # Интерфейс Store + SQLiteStore (реализация)
├── planner/     # Чистая логика планирования (нет HTTP, нет БД)
├── handlers/    # HTTP-хендлеры (зависят только от Store интерфейса)
├── middleware/  # Logging, Auth, цепочка middleware
cmd/server/      # Точка входа, роутинг, graceful shutdown
```

**Принципы:**
- Пакет `planner` ничего не знает про HTTP и БД — «текущее время» передаётся снаружи для тестируемости
- Работа с БД спрятана за интерфейсом `storage.Store`
- Ошибки не глотаются, а пробрасываются наверх
- Транзакции для атомарных операций (перестройка плана)

## База данных

**Таблицы (6):**
1. `users` — пользователи (id, name, token, created_at)
2. `availabilities` — недельные свободные окна (user_id, weekday 0-6, start_min, end_min)
3. `busy_blocks` — разовые занятые блоки (user_id, start, end, reason)
4. `tasks` — задачи (user_id, title, subject, due_date, estimated_min, priority 1-4, spent_min, status)
5. `plan_blocks` — блоки плана (task_id, user_id, start, end, is_fixed)
6. `groups` — группы (invite_code, created_by)
7. `group_members` — участники групп (group_id, user_id)

**Индексы (5+):**
- `idx_users_token` — поиск пользователя по токену (авторизация)
- `idx_avail_user` — окна пользователя (планирование)
- `idx_busy_user_time` — занятые блоки по пользователю и времени (планирование, /me/busy)
- `idx_tasks_user_due` — задачи по пользователю и дедлайну (фильтры, планирование)
- `idx_tasks_user_status` — задачи по статусу (/today, перестройка)
- `idx_plan_user_time` — блоки плана по времени (/plan, /today, перестройка)
- `idx_plan_task` — блоки по задаче (перестройка после прогресса)
- `idx_groups_invite` — группа по invite-коду (вступление)
- `idx_group_members_group/user` — участники группы (common-free, проверка членства)

Все запросы — параметризованные, никакой склейки строк.

## Время и часовые пояса

**Решение:** всё хранится в UTC в БД (`DATETIME` = RFC3339 в UTC). Входящие даты без зоны (YYYY-MM-DD) трактуются как локальная дата пользователя, конвертируются в UTC начало/конец дня.

- `due_date` задачи — дата дедлайна, планирование до 23:59:59 этого дня в локальной зоне
- `availability` — минуты от полуночи локального дня недели (0=Вс)
- `busy_block` / `plan_block` — полные timestamp с зоной (RFC3339)
- «Сегодня» = текущая дата в локальной зоне сервера (подменяется в тестах через `PlannerInput.Now`)

**Почему так:** UTC в БД — стандарт, нет проблем с переходом на летнее время. Локальная зона пользователя не хранится (MVP), используется зона сервера. Для продакшена добавили бы `tz` в пользователя.

## Нарезка задач на блоки

**Параметры (настраиваемые):**
- `MaxBlockMin = 120` — макс. длина блока (2 часа — комфортно для фокуса)
- `MinBlockMin = 30` — мин. длина блока (меньше — неэффективно)
- `BreakMin = 10` — перерыв между блоками того же задания

**Алгоритм:**
1. Задачи сортируются: приоритет (1→4), потом дедлайн (ранние→пóźдние), потом ID
2. Строится список доступных окон: свободные окна минус занятые блоки минус уже запланированные
3. Для каждой задачи берём окна по порядку, кладем блоки máx `MaxBlockMin`, но не больше окна, с перерывом `BreakMin`
4. Если окно кончилось — идём в следующее
5. Если до дедлайна не хватило минут — в предупреждения

## Порядок Middleware

```
LoggingMiddleware(AuthMiddleware(store)(handler))
```

1. **Logging (внешний)** — видит всё: и 200, и 401, и 500. Логирует метод, путь, статус, длительность.
2. **Auth (внутренний)** — проверяет `Authorization: Bearer <token>`, кладёт пользователя в контекст. На открытых маршрутах (`/health`, `/users`) не срабатывает.
3. **Handler** — бизнес-логика.

Так логирование оборачивает авторизацию — в логах видны неудачные попытки входа.

## API

Все защищённые эндпоинты требуют заголовок: `Authorization: Bearer <token>`

### Открытые

| Метод | Путь | Описание |
|-------|------|----------|
| GET | `/health` | Проверка здоровья |
| POST | `/users` | Регистрация, возвращает токен |

### Пользователь (требуют токен)

| Метод | Путь | Описание |
|-------|------|----------|
| PUT | `/me/availability` | Задать недельные окна (перезаписывает все) |
| GET | `/me/availability` | Получить свои окна |
| POST | `/me/busy` | Добавить занятый блок |
| GET | `/me/busy?from=&to=` | Список занятых блоков |
| DELETE | `/me/busy/{id}` | Удалить занятый блок |
| POST | `/tasks` | Создать задачу |
| GET | `/tasks?subject=&status=&due_before=` | Список задач с фильтрами |
| GET | `/tasks/{id}` | Получить задачу |
| PUT | `/tasks/{id}` | Обновить задачу |
| DELETE | `/tasks/{id}` | Удалить задачу |
| POST | `/tasks/{id}/log` | Записать потраченное время `{"minutes": N}` |
| POST | `/plan/rebuild` | Перестроить план на 14 дней |
| GET | `/plan?date=YYYY-MM-DD` | План на конкретный день |
| GET | `/today` | План на сегодня + просроченные + предупреждения |
| GET | `/plan.csv` | Экспорт плана в CSV |

### Группы

| Метод | Путь | Описание |
|-------|------|----------|
| POST | `/groups` | Создать группу, вернуть `invite_code` |
| POST | `/groups/join` | Вступить по коду `{"invite_code": "..."}` |
| GET | `/groups/{id}/common-free?from=&to=&min=60` | Общие свободные окна всех участников ≥ min минут |

## Примеры cURL

```bash
# Регистрация
curl -X POST http://localhost:8080/users -H "Content-Type: application/json" -d '{"name": "Alice"}'
# {"token":"abc123...","user":{"id":1,"name":"Alice","token":"abc123...","created_at":"..."}}

# Токен для следующих запросов
TOKEN="abc123..."

# Свободные окна: пн-пт 18:00-22:00, сб 10:00-16:00
curl -X PUT http://localhost:8080/me/availability -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{"weekday":1,"start_min":1080,"end_min":1320}'
curl -X PUT http://localhost:8080/me/availability -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{"weekday":2,"start_min":1080,"end_min":1320}'
curl -X PUT http://localhost:8080/me/availability -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{"weekday":3,"start_min":1080,"end_min":1320}'
curl -X PUT http://localhost:8080/me/availability -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{"weekday":4,"start_min":1080,"end_min":1320}'
curl -X PUT http://localhost:8080/me/availability -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{"weekday":5,"start_min":1080,"end_min":1320}'
curl -X PUT http://localhost:8080/me/availability -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{"weekday":6,"start_min":600,"end_min":960}'

# Занятый блок (врач)
curl -X POST http://localhost:8080/me/busy -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{"start":"2026-12-10T14:00:00Z","end":"2026-12-10T15:30:00Z","reason":"Врач"}'

# Задачи
curl -X POST http://localhost:8080/tasks -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{"title":"Курсовая","subject":"Math","due_date":"2026-12-20","estimated_min":300,"priority":2}'
curl -X POST http://localhost:8080/tasks -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{"title":"Лабораторная","subject":"Physics","due_date":"2026-12-15","estimated_min":120,"priority":1}'

# План
curl -X POST http://localhost:8080/plan/rebuild -H "Authorization: Bearer $TOKEN"
curl -X GET "http://localhost:8080/today" -H "Authorization: Bearer $TOKEN"
curl -X GET "http://localhost:8080/plan?date=2026-12-10" -H "Authorization: Bearer $TOKEN"
curl -X GET "http://localhost:8080/plan.csv" -H "Authorization: Bearer $TOKEN" > plan.csv

# Прогресс
curl -X POST http://localhost:8080/tasks/1/log -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{"minutes": 60}'
curl -X POST http://localhost:8080/plan/rebuild -H "Authorization: Bearer $TOKEN"

# Группы
curl -X POST http://localhost:8080/groups -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{"name":"Study group"}'
# {"id":1,"invite_code":"ABC123XY","created_by":1,"created_at":"..."}
curl -X POST http://localhost:8080/groups/join -H "Authorization: Bearer $TOKEN2" -H "Content-Type: application/json" -d '{"invite_code":"ABC123XY"}'
curl -X GET "http://localhost:8080/groups/1/common-free?from=2026-12-09&to=2026-12-20&min=60" -H "Authorization: Bearer $TOKEN"
```

## Сценарии приёмки

Все проверены вручную через cURL:

- **А. Простой план** — две задачи с разными сроками раскладываются по окнам, ранняя по сроку раньше
- **Б. Не помещается** — задача на 500 мин при окнах 120 мин/день → `/today` показывает предупреждение с нехваткой минут
- **В. Занятый блок** — добавлен busy поверх запланированного → после rebuild задача переехала
- **Г. Перестройка после прогресса** — логируем 60 мин из 300 → rebuild планирует только 240 мин
- **Д. Группа** — три участника с частичными пересечениями → common-free возвращает только общие окна ≥ min
- **Е. Приватность** — токен участника не даёт доступ к задачам других через любой эндпоинт
- **Ж. Чужие данные** — PUT/DELETE чужой задачи → 403 FORBIDDEN, данные нетронуты
- **З. Мусор на входе** — битый JSON, пустое тело, прошлое, отрицательные, неверный токен, без токена → JSON-ошибки с правильными кодами, сервер жив
- **И. Перезапуск** — stop/start сервера → все данные на месте (SQLite файл)

## Ошибки

Все ошибки возвращаются в JSON:
```json
{"code": "VALIDATION_ERROR", "message": "Title cannot be empty", "field": "title"}
```

Коды: 200, 201, 204, 400 (VALIDATION_ERROR, INVALID_JSON), 401 (UNAUTHORIZED), 403 (FORBIDDEN), 404 (NOT_FOUND), 409 (CONFLICT), 500 (INTERNAL).

## Тесты

```bash
# Только пакет планировщика (нет БД, нет HTTP)
go test ./internal/planner/...
```

Покрыты: пересечение окон, нарезка задач, построение доступных окон, common-free.

## Лицензия

MIT