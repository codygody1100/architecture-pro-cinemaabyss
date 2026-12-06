## Изучите [README.md](README.md) файл и структуру проекта.

## Задание 1

### Диаграмма To-Be

- [C4 Container: целевая архитектура — SVG](docs/architecture/cinemaabyss-to-be.svg).
- [Редактируемый исходник diagrams.net / draw.io](docs/architecture/cinemaabyss-to-be.drawio).

![Кинобездна: целевая архитектура, C4 Container](docs/architecture/cinemaabyss-to-be.svg)

Диаграмма показывает целевое состояние после последовательного выделения доменов. На ней обозначены граница системы, пользователь, клиентские приложения, серверные приложения, хранилища, внешние системы и направленные связи с протоколами. Контейнер в C4 означает приложение или хранилище; Kubernetes Pod, реплики и CI/CD относятся к представлению развёртывания и здесь отдельно не изображаются. Основа оформления — [C4 Container diagram](https://c4model.com/diagrams/container) и [правила нотации C4](https://c4model.com/diagrams/notation).

Полное выделение всех сервисов не является обязательством на ближайшие два месяца. Для команды из пяти Go-разработчиков, двух DevOps и двух QA первый этап ограничен Movies, Proxy, Kafka MVP, Kubernetes, Helm и CI/CD. Остальная функциональность на этом этапе остаётся в монолите.

### Домены и владение данными

| Домен / контейнер | Ответственность | Собственные данные |
| --- | --- | --- |
| **Пользователи / Users** | Регистрация, аутентификация, профиль, роли, сессии и выпуск токенов | Users DB: учётные записи, учётные данные, сессии |
| **Каталог / Movies** | Метаданные фильмов: название, описание, жанры, актёры, постеры; импорт из источников; агрегированный рейтинг | Movies DB: каталог и проекция рейтинга |
| **Коммерция / Billing** | Платежи, подписки, тарифы, скидки и промокоды; интеграции с платёжными системами, маркетплейсами и лояльностью; решение о праве на просмотр | Billing DB: платежи, подписки, промоакции, результаты партнёрских операций |
| **Просмотр / Playback** | Сопоставление фильма с источниками видео, доступность контента, проверка права доступа через Billing, выдача короткоживущего URL воспроизведения | Playback DB: идентификаторы источников, доступность, сеансы воспроизведения |
| **Активность / Activity** | Пользовательские оценки, папки избранного, история и прогресс просмотра | Activity DB: индивидуальные оценки, избранное, история |
| **Рекомендации / Recommendations** | Адаптация событий к API внешнего рекомендателя, асинхронный запуск расчёта и получение результатов, выдача сохранённых подборок | Recommendations DB: готовые подборки, задания и статусы расчёта |

Backend-сервисы реализуются на Go, что соответствует компетенциям команды. Платежи, подписки и скидки объединены в один домен: активацию подписки после подтверждённого платежа можно согласованно сохранить одной локальной транзакцией. Выделять их в три сервиса на первом этапе неоправданно сложно.

Каждый сервис владеет своим логическим хранилищем PostgreSQL и отдельной ролью доступа. Физический кластер PostgreSQL может быть общим для экономии ресурсов, но межсервисные SQL-запросы, JOIN и внешние ключи между доменами запрещены. Идентификаторы передаются через API и события. Это отделяет владение данными, хотя общий кластер остаётся общей областью отказа.

Источник истины для оценки пользователя — Activity. Movies хранит только вычисляемую проекцию общего рейтинга, обновляемую по событиям. Recommendations хранит результаты расчёта, а не копию всех пользовательских данных. Видео и его метаданные также разделены: каталог находится в Movies, сведения о доступе к видео — в Playback.

### Единая точка входа и синхронные взаимодействия

Все обращения к бизнес-API проходят через **API Gateway / Proxy**. Kubernetes Ingress доставляет внешний HTTPS-трафик в Gateway; доменные сервисы не публикуются наружу напрямую. Gateway проверяет токены, ограничивает частоту запросов, назначает correlation ID и маршрутизирует запросы. Проверка прав на конкретные данные остаётся обязанностью сервиса-владельца.

В том же приложении Gateway находятся адаптеры ответов для Web, Mobile и Smart TV: состав полей, пагинация и агрегация нескольких ответов. Например, мобильный каталог возвращает компактные карточки, а TV — подборки с постерами для большого экрана. Это функции Backend for Frontend, пока без трёх дополнительных развёртываемых сервисов. Существующие REST-контракты сохраняются; несовместимые изменения получают новую версию API.

| Сценарий | Основной маршрут и результат |
| --- | --- |
| Вход в систему | Клиент → Gateway → Users. Users выдаёт токен; Gateway проверяет его подпись по ключам Users, не обращаясь к Users на каждый запрос |
| Просмотр каталога | Клиент → Gateway → Movies. Gateway может дополнить ответ сохранённой подборкой из Recommendations |
| Оценка или избранное | Клиент → Gateway → Activity. Изменение подтверждается после записи в Activity DB; обновление общего рейтинга происходит позднее |
| Покупка подписки | Клиент → Gateway → Billing → платёжный провайдер. Billing сохраняет состояние `pending`, проверяет результат у провайдера и только после подтверждения активирует подписку |
| Запуск видео | Клиент → Gateway → Playback → Billing. После проверки права доступа Playback получает URL у источника и возвращает его клиенту; видеопоток идёт непосредственно от источника/CDN к клиенту |
| История и прогресс | Клиентский плеер отправляет фактические события просмотра через Gateway в Activity; получение URL само по себе не считается просмотром |

Для оплаты выбран запрос статуса у провайдера с последующей фоновой сверкой незавершённых операций. Если конкретный поставщик требует webhook, его публичный маршрут также проходит через Gateway, а подпись и повторную доставку проверяет Billing. На диаграмме показан базовый вариант с polling. Повтор команды оплаты использует ключ идемпотентности, связанный с операцией Billing.

HTTP-вызовы между сервисами имеют ограниченные тайм-ауты. Повторяются только безопасные либо явно идемпотентные операции. При недоступности рекомендателя выдаётся последняя готовая подборка или обычный каталог. При недоступности Billing новый доступ к видео не разрешается автоматически: это осознанная цена актуальной проверки подписки. Уже выданные URL действуют до окончания короткого срока жизни.

### Асинхронная интеграция

Kafka используется для распространения изменений и фоновой обработки. Сервисы публикуют события своего домена и подписываются на нужные события напрямую. Общий Events Service не становится обязательным посредником всех бизнес-операций.

| Производитель | Топик и примеры событий | Потребитель / назначение |
| --- | --- | --- |
| Users | `user-events`: `user.registered`, `user.updated` | Recommendations: подготовка и актуализация подборок |
| Activity | `activity-events`: `view.recorded`, `rating.changed` | Recommendations: сигналы предпочтений; Movies: пересчёт рейтинга по `rating.changed` |
| Movies | `movie-events`: `movie.updated` | Recommendations: актуализация каталога для расчёта |
| Billing | `payment-events`: `payment.succeeded`, `payment.failed`; `subscription-events`: `subscription.activated`, `subscription.expired` | Контракты для будущих интеграций; обязательного бизнес-потребителя в этой версии нет. Проверка доступа пока синхронная |

Каждый независимый потребитель использует отдельную consumer group. Ключ партиционирования выбирается по агрегату: для изменения оценки — `movie_id`, для истории — `user_id`, для подписки — `subscription_id`. Порядок гарантируется в пределах партиции, а не между всеми событиями системы. В конверте события передаются `event_id`, `event_type`, `schema_version`, `aggregate_id`, `aggregate_version`, `occurred_at` и `correlation_id`; версия агрегата сравнивается только внутри соответствующего агрегата.

Для целевой системы изменение бизнес-данных и запись события в **transactional outbox** выполняются одной транзакцией PostgreSQL. Фоновый издатель в составе сервиса доставляет outbox в Kafka с повторами. Потребитель фиксирует обработанный `event_id` вместе со своим изменением в локальной транзакции и подтверждает Kafka offset после неё. Дубликаты допустимы, повторный бизнес-эффект — нет. Необрабатываемые сообщения после ограниченного числа попыток попадают в DLQ с оповещением и возможностью повторной обработки. Это проектное решение для доставки как минимум один раз; Kafka сама по себе не обеспечивает атомарность между SQL-записью и событием. См. [гарантии доставки Apache Kafka](https://kafka.apache.org/41/design/design/#message-delivery-semantics).

Для `rating.changed` передаются идентификаторы пользователя и фильма, новая оценка и её версия. Movies хранит последнюю применённую версию оценки пользователя и обновляет сумму/количество транзакционно, чтобы повтор или запоздавшее событие не искажали агрегат. Оценка видна автору сразу через Activity, а общий рейтинг и рекомендации согласуются с задержкой.

Recommendations асинхронно принимает сигналы из Kafka, создаёт задание во внешнем рекомендателе и получает результат фоновым опросом. Пользовательский запрос читает готовый результат из Recommendations DB и не ждёт расчёта. Конкретный протокол заданий и возможность polling — допущение, которое проверяется по контракту действующего поставщика; адаптер изолирует эту зависимость от остальных доменов.

### Переход без простоя

1. **Зафиксировать совместимость.** Снять базовые показатели ошибок и задержек, проверить REST-контракты и ключевые сценарии Postman. До переключения трафика определить допустимые отклонения и условия отката.
2. **Поставить Gateway перед монолитом.** Сохранить клиентские URL; первоначально направлять весь бизнес-трафик в монолит. Перенос в Kubernetes выполнять через параллельное развёртывание и переключение балансировки после readiness-проверок, сохраняя доступ к действующей БД и совместимость сессий.
3. **Переключать чтение каталога на Movies.** Использовать Strangler Fig и флаги `GRADUAL_MIGRATION`, `MOVIES_MIGRATION_PERCENT`: 0 → 5 → 25 → 50 → 100% после проверки метрик и контрактов. На этом этапе общие таблицы `movies` и `movie_genres` — временный компромисс имеющегося шаблона. При регрессии вернуть долю чтений в 0%.
4. **Назначить единственного владельца записи.** Запросы изменения каталога сначала всегда направлять в монолит; затем целиком передать Movies после завершения старых запросов записи. Не распределять записи случайно между двумя реализациями. Удалить прямые записи каталога из монолита; оставшиеся зависимости перевести на API Movies. После передачи владения откатывать версию Movies, а не включать второго писателя.
5. **Завершить первый релиз.** Перенести приложения и инфраструктуру в Kubernetes, оформить Helm и CI/CD. Реализовать учебный Events MVP: API → producer → Kafka → consumer → лог, с топиками `movie-events`, `user-events`, `payment-events`. Он проверяет технологию; надёжные доменные outbox и новые топики относятся к дальнейшему развитию.
6. **Последовательно отделять данные и остальные домены.** После стабилизации Movies вынести его таблицы в собственное логическое хранилище: фоновая копия, перенос текущих изменений, сверка и отдельный управляемый cutover с одним писателем. Схему менять по expand/contract, сохраняя совместимость соседних версий. Затем выделять остальные домены по нагрузке и частоте изменений; приоритет каждого шага подтверждать метриками.

Общая БД остаётся на этапе первого релиза, поэтому откат маршрутизации чтений не требует обратного переноса данных. Отделение БД — отдельная миграция: перед ней необходим проверенный сценарий переключения записей, их временного буферирования/дренирования и возврата. Нельзя просто переключить запросы на отставшую копию или старую БД после начала записи в новую. Требование отсутствия простоя подтверждается нагрузочными проверками переключения, а не самим наличием Kubernetes.

### Надёжность, масштабирование и доставка

- Gateway и серверные приложения развёртываются независимо через Helm. В production — минимум две реплики критичных stateless-приложений, разнесение по узлам, readiness/startup/liveness probes, корректное завершение запросов и `RollingUpdate` с `maxUnavailable: 0`, `maxSurge: 1`. Конфигурация требует запаса ресурсов; [механика Deployment](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/) не заменяет проверки доступности зависимостей.
- HPA масштабирует отдельные сервисы по CPU и прикладным метрикам. Число Kafka consumers согласуется с числом партиций и lag. PostgreSQL требует отдельного плана ёмкости, резервного копирования, восстановления и failover; Kafka — репликации и устойчивого хранилища. Однорепличный учебный стенд не считается отказоустойчивой production-конфигурацией.
- API Gateway имеет несколько реплик за Kubernetes Service и Ingress: единая логическая точка входа не означает один процесс. Базы и Kafka не публикуются клиентам. Секреты и ключи поставщиков передаются через механизм секретов окружения, а не включаются в код или диаграмму.
- CI/CD: проверка кода и API-контрактов → сборка образа с неизменяемым тегом commit SHA → проверка в тестовом окружении → Helm-развёртывание с контролем rollout → smoke-тесты. Откат образа допускается только при совместимой схеме данных; разрушительные миграции отделяются от релиза приложения.
- Наблюдаемость: частота ошибок, p95/p99, трассировки с correlation ID, состояние rollout, Kafka lag, возраст outbox, DLQ и доступность внешних API. Конкретные SLO/RTO/RPO согласуются по бизнес-требованиям и замерам: исходное условие численных значений не задаёт.

Предполагается, что источники контента могут отдавать видео клиенту напрямую по ограниченному по времени URL; собственное хранение, транскодирование и DRM не определены условием и потребуют отдельного проектирования, если такого API у поставщиков нет. Границы доменов, выделенные хранилища, адаптация клиентских ответов и новые события — предлагаемые решения To-Be, а не описание уже работающего кода.


## Задание 2

### Выполненное решение и проверка

Реализованы два Go-сервиса: [Proxy](src/microservices/proxy/main.go) и [Events](src/microservices/events/main.go). Для каждого добавлены Dockerfile, Go-модуль и модульные тесты. Монолит и Movies не изменялись. Ниже приведены результаты запуска 6 декабря 2026 года; исходная постановка задания сохранена после решения.

#### Proxy / Strangler Fig

Proxy на порту `8000` использует стандартный `net/http/httputil.ReverseProxy`. Сохраняет HTTP-метод, тело, query-параметры, заголовки и ответ upstream. В ответ добавляет диагностический заголовок `X-Backend: monolith|movies|events`; выбранное направление также записывается в лог.

| Запрос / настройка | Поведение |
| --- | --- |
| `GET /health` | `200`, текст `Strangler Fig Proxy is healthy` |
| `GET` / `HEAD /api/movies` и подмаршруты | При `GRADUAL_MIGRATION=true` доля запросов в Movies задаётся `MOVIES_MIGRATION_PERCENT` от 0 до 100; остальные идут в монолит |
| `GRADUAL_MIGRATION=false` | Постепенное переключение отключено: все чтения Movies идут в новый сервис, как предусмотрено исходным README |
| Запись в `/api/movies` | Всегда направляется в `MOVIES_WRITE_BACKEND`: по умолчанию `monolith`, после отдельного переключения владельца — `movies`. Процент чтений на запись не влияет |
| `/api/movies/health` | Всегда направляется в Movies, чтобы проверять именно его работоспособность |
| `/api/events` и подмаршруты | Events Service |
| Остальные запросы | Монолит |

Процент выбирается независимо для каждого запроса; 50% означает вероятность, а не обязательное равенство на любой короткой серии. Некорректные URL, флаги и процент за пределами 0–100 останавливают сервис с понятной ошибкой конфигурации. Недоступный upstream возвращает `502`, истечение общего тайм-аута — `504`; автоматического повторного выполнения бизнес-запроса на другом backend нет. Предусмотрены тайм-ауты и graceful shutdown.

Отдельный владелец записи реализует решение задания 1 и предотвращает случайное распределение команд записи между реализациями на Gateway. Прямые учебные API монолита и Movies по-прежнему доступны для исходных Postman-тестов; запрет прямой записи на уровне БД относится к последующим этапам миграции.

Проверка изменяла **именно docker-compose.yml**, пересоздавала только Proxy и выполняла по 200 запросов к `/api/movies` на каждом шаге. После проверки исходная конфигурация восстановлена: `true / 50`, владелец записи `monolith`.

| GRADUAL_MIGRATION | MOVIES_MIGRATION_PERCENT | Ответы монолита | Ответы Movies |
| --- | --- | --- | --- |
| `true` | 0 | 200 | 0 |
| `true` | 50 | 100 | 100 |
| `true` | 100 | 0 | 200 |
| `false` | 0 | 0 | 200 |

Все ответы были `200`, данные каталога совпали. Дополнительно проверены маршруты пользователей и health, создание фильма через владельца записи и его чтение через Movies с тем же ID. [Фактический результат проверки](docs/task2/migration-results.json), [повторяемый сценарий проверки](tests/integration/check_migration.py).

#### Events / Kafka MVP

Events на порту `8082` использует Kafka-клиент Sarama v1.45.2, совместимый с Go 1.23 шаблона. API соответствует [спецификации](api-specification.yaml):

| Endpoint | Топик | Ключ сообщения |
| --- | --- | --- |
| `POST /api/events/movie` | `movie-events` | `movie_id` |
| `POST /api/events/user` | `user-events` | `user_id` |
| `POST /api/events/payment` | `payment-events` | `payment_id` |
| `GET /api/events/health` | Проверка готовности consumer и получения метаданных Kafka | — |

Обработчик проверяет JSON, обязательные поля и типы, положительные идентификаторы и время RFC 3339; размер тела ограничен 1 MiB. Для рейтинга допускается диапазон 0–10, для суммы — неотрицательное значение. Некорректные события возвращают `400` и не отправляются в Kafka.

Сообщение содержит случайный уникальный `id`, `type`, время создания `timestamp` в UTC и исходный `payload`. Синхронный producer ожидает подтверждения брокера и возвращает `201` с `status: success`, событием и **фактическими** `partition` / `offset`. При ошибке публикации возвращается `500`; health при неготовности — `503`.

В этом же процессе работает consumer group `cinemaabyss-events-mvp` (настраивается через `KAFKA_GROUP_ID`), читающая все три топика. Полученное сообщение записывается в лог вместе с топиком, партицией и offset; затем отмечается обработанным для сохранения позиции. При отсутствии сохранённой позиции чтение начинается с самого раннего доступного сообщения. При завершении процесса HTTP-запросы дренируются, consumer останавливается и клиенты Kafka закрываются.

Producer использует `acks=all` и идемпотентные повторы на уровне Kafka. Это не делает повтор HTTP-запроса идемпотентным: каждый новый вызов создаёт новое событие. Consumer допускает повторную запись события в лог при восстановлении. Outbox, DLQ и бизнес-дедупликация из To-Be в учебный MVP не входят.

В Compose настроены внутренний listener `kafka:9092`, внешний `localhost:9092`, replication factor 1 для служебного топика consumer offsets и проверки готовности зависимостей. Events не зависит от PostgreSQL; Proxy можно запустить без Events для первой части задания. Исходные версии Kafka/ZooKeeper сохранены; это одноброкерный учебный стенд. Отдельные постоянные тома Kafka/ZooKeeper не добавлялись: пересоздание их контейнеров не является сценарием сохранности истории событий.

#### Запуск и результаты

```bash
docker compose up -d --build --wait --wait-timeout 120
curl -i http://localhost:8000/api/movies

cd tests/postman
npm ci
npm run test:local
```

Для повторения дополнительных проверок из корня репозитория:

```bash
python tests/integration/check_migration.py
python tests/integration/check_events.py
docker compose logs events-service
```

Модульные тесты и статический анализ запускаются командой `go test ./...` и `go vet ./...` отдельно в каждой директории нового сервиса. Проверяются границы маршрутов, 0/50/100%, отключение постепенной миграции, владелец записи, сохранение запроса и ответа, недоступность upstream, валидация событий и ошибки producer.

**Исходная Postman-коллекция прошла полностью: 22 запроса, 42 assertions, 0 ошибок, 0 пропусков**, включая Events. В зависимости тестового раннера добавлен совместимый `newman-reporter-htmlextra`, который уже был указан в настройках, но отсутствовал в package.json. Удалена ссылка на несуществующий пользовательский HTML-шаблон `default`.

- [HTML-отчёт Newman/Postman](docs/task2/postman-report.html), [JUnit XML](docs/task2/postman-junit.xml), [вывод тестов](docs/task2/postman-output.txt).
- [Проверка API → Kafka → consumer](docs/task2/events-results.json): три дополнительных события отправлены через Gateway; их ID, топики, партиции и offsets сопоставлены с реальными строками `consumed` в логах Events. [Сценарий проверки](tests/integration/check_events.py).

## Задание 3

### CI/CD

Доработаны [.github/workflows/docker-build-push.yml](.github/workflows/docker-build-push.yml) и [api-tests.yml](.github/workflows/api-tests.yml). При push в `cinema` и `main` сначала выполняются Go-тесты с race detector, vet, Postman и интеграционные проверки миграции и Kafka. После успешных тестов собираются и публикуются четыре образа: `monolith`, `movies-service`, `proxy-service`, `events-service`. Отчёты тестов доступны в artifacts сборки.

**Результат:** [успешная сборка № 2](https://github.com/codygody1100/architecture-pro-cinemaabyss/actions/runs/47650475230), commit `66a775fefdee0f3db99696bb5d528174319d0449`. Все пять job завершились с `success`.

Образы опубликованы в `ghcr.io/codygody1100/architecture-pro-cinemaabyss/<service>` с тегами `cinema` и `sha-66a775fefdee0f3db99696bb5d528174319d0449`. Все четыре доступны публично, проверено анонимное получение манифестов. [Digest образов](docs/task3/registry.json) и [результат GitHub Actions](docs/task3/ci.json) сохранены в репозитории. PAT для скачивания не требуется; учётные данные в Git не добавлялись.

### Kubernetes

Созданы Deployment и Service в [proxy-service.yaml](src/kubernetes/proxy-service.yaml) и [events-service.yaml](src/kubernetes/events-service.yaml) — в этом репозитории файл Events называется во множественном числе. Proxy работает в двух репликах, Events — в одной. Добавлены ресурсы, probes и RollingUpdate. В [ConfigMap](src/kubernetes/configmap.yaml) заданы адрес Events, Kafka brokers, consumer group и флаги миграции. В [Ingress](src/kubernetes/ingress.yaml) HTTPS-запросы `/api/events` и `/` проходят через Proxy.

Исправлены пути образов монолита и Movies, liveness монолита, каталог данных ZooKeeper и настройки Kafka для одного брокера. Heap Kafka ограничен 512 MiB при лимите контейнера 1 GiB. Манифесты проверены kubeconform: **22 ресурса валидны**, ошибок нет; workflow проверены actionlint.

Развёрнут отдельный локальный Minikube с Kubernetes **1.34.3**. Все **8 pod'ов Ready**, перезапусков контейнеров на момент проверки нет. В кластере закреплены образы успешной сборки по SHA-тегу. Состояние сохранено в [pods.txt](docs/task3/pods.txt) и [pods.json с imageID](docs/task3/pods.json).

CI публикует образы в GHCR; развёртывание в локальный Kubernetes выполнено отдельно. Пошаговые команды, выпуск TLS-сертификата, port-forward и повторный запуск тестов описаны в [инструкции](docs/task3/README.md).

### Результаты проверки

Проверено **6 декабря 2026 года** через `https://cinemaabyss.example.com`. Локальный домен направляется на `127.0.0.1` параметрами `--resolve`; TLS проверяется с явно переданным локальным CA. Вход проходит через HTTPS Ingress и Proxy.

- **Postman: 22 запроса, 42 проверки, 0 ошибок**, включая health-check. [Вывод Newman](docs/task3/postman-output.txt), [JUnit](docs/task3/postman-junit.xml).
- **GET /api/movies:** `200 OK`, `X-Backend: movies`, список фильмов. [Полный ответ](docs/task3/movies-response.txt).
- **User / Payment / Movie:** HTTP `201`, события записаны в Kafka и прочитаны consumer. Совпадение ID, partition и offset проверено автоматически. [Логи Events](docs/task3/events-service.txt), [отчёт интеграционного теста](docs/task3/kubernetes.json).
- **Kafka consumer lag: 0** во всех трёх топиках. [Состояние consumer group](docs/task3/consumer-group.txt).

Проверка feature flag на образах последней сборки:

| MOVIES_MIGRATION_PERCENT | Запросов | Монолит | Movies |
| --- | ---: | ---: | ---: |
| 0 | 200 | 200 | 0 |
| 50 | 200 | 102 | 98 |
| 100 | 200 | 0 | 200 |

Данные фильмов совпадают у обоих backend. Значение 50% вероятностное, поэтому фактическое число запросов может отличаться от 100/100. После изменения ConfigMap выполняется rolling restart Proxy: переменные окружения pod не обновляются автоматически. Итоговая доля миграции восстановлена в **100%**, запись фильмов остаётся у `MOVIES_WRITE_BACKEND=monolith`.

Повторная проверка выполняется скриптом [check_kubernetes.py](tests/integration/check_kubernetes.py), который требует явно указать kubeconfig, context и CA; исходные feature flags восстанавливаются в `finally`.

## Задание 4

Реализован [Helm-чарт CinemaAbyss](src/kubernetes/helm), версия **0.2.0**. Он устанавливает Proxy, Events, Movies, монолит, PostgreSQL, Kafka и ZooKeeper. [Инструкция установки и обновления](src/kubernetes/helm/README.md) содержит требования к ingress, TLS, хранилищу и команды для ревьюера.

### Изменения

- Заполнены Deployment и Service для Proxy и Events: образы, порты, окружение, ресурсы, probes и RollingUpdate задаются через values. Proxy по умолчанию имеет две реплики.
- Все приложения используют публичные образы собственного GHCR, закреплённые SHA-тегом успешной сборки задания 3. `imagePullSecrets` — список существующих секретов, по умолчанию пустой.
- Исправлен адрес Movies; добавлены адрес Events, Kafka brokers, consumer group и владелец записи фильмов. Все ресурсы используют namespace релиза, а HTTPS Ingress направляет запросы через Proxy.
- Checksum-аннотации ConfigMap и Secret обеспечивают автоматический rollout при `helm upgrade`. InitContainer ожидает PostgreSQL перед запуском монолита и Movies.
- Перенесены настройки Kafka для одного брокера и правильный путь данных ZooKeeper. Поддержаны PVC и emptyDir; PVC сохраняются при удалении релиза.
- Добавлены валидация values и `helm test`, проверяющий API через Proxy.

### Установка и проверка

После подготовки ingress controller и TLS Secret по инструкции чарта:

```bash
helm lint ./src/kubernetes/helm --strict
helm install cinemaabyss ./src/kubernetes/helm --namespace cinemaabyss --create-namespace --wait --timeout 5m
helm test cinemaabyss --namespace cinemaabyss --logs --timeout 2m
```

Чистая установка проверена в отдельном namespace: все восемь pod'ов готовы, `helm test` успешен. Основной стенд задания 3 передан под управление Helm с `--take-ownership`: PVC и существующие данные сохранены. Он уже установлен, для дальнейших изменений используется `helm upgrade`.

**Результаты:** Helm **3.19.0**, Kubernetes **1.34.3**, релиз `cinemaabyss` **deployed**, revision **3**. `helm lint` и проверки схем прошли. Полная Postman-коллекция через HTTPS: **22 запроса, 42 проверки, 0 ошибок**. Запрос `https://cinemaabyss.example.com/api/movies` возвращает **200 OK**, **X-Backend: movies** и список фильмов. События обработаны consumer, lag по всем трём топикам равен нулю.

Проверено обновление feature flag через Helm: при 0% все 20 запросов ушли в монолит, при 100% все 20 — в Movies; данные совпали. Отдельный перезапуск pod'ов не потребовался. Итоговая доля миграции — **100%**.

```bash
helm upgrade cinemaabyss ./src/kubernetes/helm -n cinemaabyss --reuse-values --set config.moviesMigrationPercent=100 --wait --timeout 5m
```

Фактические результаты сохранены в [отчёте проверки](docs/task4/README.md), включая [историю релиза](docs/task4/history.json), [HTTPS-ответ](docs/task4/movies-response.txt), [результат обновления](docs/task4/upgrade-results.json) и [вывод Postman](docs/task4/postman-output.txt).


# Задание 5. Istio и Circuit Breaker

Istio **1.30.9** развёрнут через Helm в учебном кластере `cinemaabyss` с Kubernetes **1.34.3**. Установлены `istio-base`, `istiod` и `istio-ingressgateway`. Версия закреплена и совместима с версией Kubernetes стенда.

Конфигурация:

- [DestinationRule и VirtualService для monolith и movies](src/kubernetes/circuit-breaker-config.yaml).
- [Параметры istiod](src/kubernetes/istio/istiod-values.yaml) и [внутреннего gateway](src/kubernetes/istio/gateway-values.yaml).
- [Fortio с Envoy](src/kubernetes/istio/fortio.yaml), версия Fortio `1.69.4`.
- [Автоматическая проверка](tests/integration/check_circuit_breaker.py) и [сохранённый отчёт](docs/task5/README.md).

## Подключение сервисов

В Helm-чарт добавлен параметр `istio.enabled`, по умолчанию `false`. При включении `monolith`, `movies-service`, `proxy-service`, `events-service` и тестовый Pod получают Envoy. Используются native sidecars: Envoy запускается **перед** initContainer `wait-for-database`, а после завершения Helm test корректно останавливается. Нужен Kubernetes ≥ 1.29 с включёнными native sidecars; на стенде используется 1.34.3. PostgreSQL, Kafka и ZooKeeper явно исключены из инъекции.

Входящий HTTPS-запрос проходит по прежнему пути: `nginx Ingress → proxy-service → movies-service/monolith`. Circuit Breaker работает на исходящем Envoy вызывающей стороны, включая Proxy и Fortio. Istio ingress gateway установлен как `ClusterIP`, но в этот маршрут пока не включён. Между сервисами с Envoy действует автоматический mTLS; режим STRICT для всего namespace не включался, поскольку nginx находится вне mesh.

## Настройка Circuit Breaker

Для обоих сервисов заданы одинаковые учебные пороги:

| Параметр | Значение | Назначение |
| --- | --- | --- |
| `tcp.maxConnections` | 1 | Ограничивает число исходящих TCP-соединений |
| `http.http1MaxPendingRequests` | 1 | Ограничивает очередь запросов, ожидающих соединение |
| `http.http2MaxRequests` | 1 | Ограничивает активные запросы; действует и для HTTP/1.1 |
| `http.maxRequestsPerConnection` | 1 | Закрывает upstream-соединение после запроса, облегчая демонстрацию переполнения |
| `VirtualService.retries.attempts` | 0 | Отключает повторы HTTP-запросов, чтобы они не скрывали отказы |
| `VirtualService.timeout` | 10s | Ограничивает время запроса |
| `outlierDetection.consecutive5xxErrors` | 5 | Порог последовательных ответов 5xx от backend для исключения endpoint |
| `baseEjectionTime` / `interval` | 30s / 5s | Базовое время исключения endpoint и интервал анализа |

`connectionPool.http.maxRetries: 1` задаёт дополнительный предел одновременных повторов, но маршруты запрещают сами повторы через `attempts: 0`. `splitExternalLocalOriginErrors: true` разделяет локальные сетевые ошибки и ответы backend. `maxEjectionPercent: 100`, `minHealthPercent: 0` допускают исключение даже единственной неисправной реплики: в этом случае клиент получит 503, пока endpoint не вернётся.

Пределы применяются **отдельно в каждом Envoy**, а не как общий лимит всего сервиса. Они намеренно малы для лабораторной проверки; рабочие значения нужно подбирать нагрузочными замерами. Проверка ниже доказывает ограничение очереди и активных запросов. Исключение endpoint по серии ошибок backend настроено, но искусственные ошибки приложения в этом тесте не создавались.

## Повторение установки

Команды запускаются из корня репозитория в PowerShell после подготовки стенда задания 4. Нужны Helm 3, kubectl и доступ к образам Docker Hub. На локальном стенде Helm расположен в `tmp/task4/bin/windows-amd64/helm.exe`; в командах ниже предполагается, что `helm` доступен через PATH.

```powershell
# Для другого учебного кластера укажите его kubeconfig и context.
$env:KUBECONFIG = (Resolve-Path ./tmp/task3/kubeconfig).Path
$context = "cinemaabyss"
$istioVersion = "1.30.9"

helm repo add istio https://istio-release.storage.googleapis.com/charts
helm repo update istio
helm upgrade --install istio-base istio/base --version $istioVersion --kube-context $context -n istio-system --create-namespace --set defaultRevision=default --wait
helm upgrade --install istiod istio/istiod --version $istioVersion --kube-context $context -n istio-system -f src/kubernetes/istio/istiod-values.yaml --wait --timeout 5m
helm upgrade --install istio-ingressgateway istio/gateway --version $istioVersion --kube-context $context -n istio-system -f src/kubernetes/istio/gateway-values.yaml --wait --timeout 5m

kubectl --context $context label namespace cinemaabyss istio-injection=enabled --overwrite
helm upgrade --install cinemaabyss ./src/kubernetes/helm --kube-context $context -n cinemaabyss --set istio.enabled=true --wait --atomic --timeout 8m
kubectl --context $context -n cinemaabyss get pods
kubectl --context $context apply -f src/kubernetes/circuit-breaker-config.yaml -f src/kubernetes/istio/fortio.yaml
kubectl --context $context -n cinemaabyss rollout status deployment/fortio --timeout=180s
```

Если для задания 4 применялся собственный values-файл, передайте его и при обновлении. Изменение параметра Helm обновляет pod template и запускает rollout: одна только метка namespace не добавляет Envoy в уже работающие Pod. После обновления у приложений и Fortio ожидается `2/2`, у PostgreSQL/Kafka/ZooKeeper — `1/1`.

## Проверка Fortio

```powershell
python tests/integration/check_circuit_breaker.py --kubeconfig $env:KUBECONFIG --context $context --output tmp/task5/results
```

Скрипт проверяет реальные пороги Envoy, затем для каждого сервиса выполняет 20 последовательных запросов, 500 запросов в 50 потоков и ещё 20 последовательных запросов после нагрузки. Сохраняет JSON и вывод Fortio, счётчики до/после и примеры логов `503 UO`. При отсутствии перегрузочных отказов либо ошибке обычных запросов завершается с ошибкой.

Те же нагрузочные запросы и статистику можно посмотреть вручную:

```powershell
$fortioPod = kubectl --context $context -n cinemaabyss get pod -l app=fortio -o jsonpath='{.items[0].metadata.name}'
kubectl --context $context -n cinemaabyss exec $fortioPod -c fortio -- fortio load -c 50 -qps 0 -n 500 -allow-initial-errors -loglevel Warning http://monolith:8080/api/movies
kubectl --context $context -n cinemaabyss exec $fortioPod -c fortio -- fortio load -c 50 -qps 0 -n 500 -allow-initial-errors -loglevel Warning http://movies-service:8081/api/movies
kubectl --context $context -n cinemaabyss exec $fortioPod -c istio-proxy -- pilot-agent request GET stats | Select-String '(monolith|movies-service).*upstream_rq_(pending|active)_overflow'
kubectl --context $context -n cinemaabyss logs $fortioPod -c istio-proxy --tail=100 | Select-String '503 UO'
```

Результат **6 декабря 2026 года, 16:31 МСК**:

| Сервис | До нагрузки: HTTP 200 | Под нагрузкой: HTTP 200 / 503 | Δ pending overflow | Δ active overflow | После: HTTP 200 |
| --- | --- | --- | --- | --- | --- |
| monolith | 20/20 | 6 / 494 | 280 | 214 | 20/20 |
| movies-service | 20/20 | 10 / 490 | 317 | 173 | 20/20 |

Здесь 503 — ожидаемый отказ Envoy из-за перегрузки: это подтверждается флагом `UO` и ростом `upstream_rq_pending_overflow` / `upstream_rq_active_overflow`. В данном прогоне сумма двух приращений равна числу ответов 503. **`upstream_rq_pending_total` не является счётчиком срабатываний Circuit Breaker**: это число запросов, поставленных в очередь. При повторном запуске распределение ответов может измениться.

Исходные выводы команд доступны в [docs/task5/results](docs/task5/results).

Дополнительно прошли `helm lint --strict` с Istio и без него, `helm test` и Postman: **22 запроса, 42 проверки, 0 ошибок**. `https://cinemaabyss.example.com/api/movies` после нагрузки вернул HTTP 200, `X-Backend: movies` и список фильмов.

## Отключение демонстрации

Стенд оставлен работающим. Чтобы убрать низкие лимиты и нагрузочный клиент, сохранив приложение и данные:

```powershell
kubectl --context $context delete -f src/kubernetes/circuit-breaker-config.yaml -f src/kubernetes/istio/fortio.yaml
```

Документация: [установка Istio через Helm](https://istio.io/latest/docs/setup/install/helm/), [поддерживаемые версии](https://istio.io/latest/docs/releases/supported-releases/), [Circuit Breaking](https://istio.io/latest/docs/tasks/traffic-management/circuit-breaking/), [DestinationRule](https://istio.io/latest/docs/reference/config/networking/destination-rule/).
