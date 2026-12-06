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

- [Скриншот результатов Newman/Postman](docs/task2/postman-tests.png), [HTML-отчёт](docs/task2/postman-report.html), [JUnit XML](docs/task2/postman-junit.xml), [вывод тестов](docs/task2/postman-output.txt).
- [Скриншот состояния топиков Kafka UI](docs/task2/kafka-topics.png): по два сообщения в `movie-events`, `user-events`, `payment-events` на момент снимка.
- [Проверка API → Kafka → consumer](docs/task2/events-results.json): три дополнительных события отправлены через Gateway; их ID, топики, партиции и offsets сопоставлены с реальными строками `consumed` в логах Events. [Сценарий проверки](tests/integration/check_events.py).

![Postman/Newman: 42 успешные проверки](docs/task2/postman-tests.png)

![Kafka UI: топики и сообщения](docs/task2/kafka-topics.png)


## Задание 3

Команда начала переезд в Kubernetes для лучшего масштабирования и повышения надежности. 
Вам, как архитектору осталось самое сложное:
 - реализовать CI/CD для сборки прокси сервиса
 - реализовать необходимые конфигурационные файлы для переключения трафика.


### CI/CD

 В папке .github/worflows доработайте деплой новых сервисов proxy и events в docker-build-push.yml , чтобы api-tests при сборке отрабатывали корректно при отправке коммита в вашу новую ветку.

Нужно доработать 
```yaml
on:
  push:
    branches: [ main ]
    paths:
      - 'src/**'
      - '.github/workflows/docker-build-push.yml'
  release:
    types: [published]
```
и добавить необходимые шаги в блок
```yaml
jobs:
  build-and-push:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      packages: write

    steps:
      - name: Checkout repository
        uses: actions/checkout@v3

      - name: Set up Docker Buildx
        uses: docker/setup-buildx-action@v2

      - name: Log in to the Container registry
        uses: docker/login-action@v2
        with:
          registry: ${{ env.REGISTRY }}
          username: ${{ github.actor }}
          password: ${{ secrets.GITHUB_TOKEN }}

```
Как только сборка отработает и в github registry появятся ваши образы, можно переходить к блоку настройки Kubernetes
Успешным результатом данного шага является "зеленая" сборка и "зеленые" тесты


### Proxy в Kubernetes

#### Шаг 1
Для деплоя в kubernetes необходимо залогиниться в docker registry Github'а.
1. Создайте Personal Access Token (PAT) https://github.com/settings/tokens . Создавайте class с правом read:packages
2. В src/kubernetes/*.yaml (event-service, monolith, movies-service и proxy-service)  отредактируйте путь до ваших образов 
```bash
 spec:
      containers:
      - name: events-service
        image: ghcr.io/ваш логин/имя репозитория/events-service:latest
```
3. Добавьте в секрет src/kubernetes/dockerconfigsecret.yaml в поле
```bash
 .dockerconfigjson: значение в base64 файла ~/.docker/config.json
```

4. Если в ~/.docker/config.json нет значения для аутентификации
```json
{
        "auths": {
                "ghcr.io": {
                       тут пусто
                }
        }
}
```
то выполните 

и добавьте

```json 
 "auth": "имя пользователя:токен в base64"
```

Чтобы получить значение в base64 можно выполнить команду
```bash
 echo -n ваш_логин:ваш_токен | base64
```

После заполнения config.json, также прогоните содержимое через base64

```bash
cat .docker/config.json | base64
```

и полученное значение добавляем в

```bash
 .dockerconfigjson: значение в base64 файла ~/.docker/config.json
```

#### Шаг 2

  Доработайте src/kubernetes/event-service.yaml и src/kubernetes/proxy-service.yaml

  - Необходимо создать Deployment и Service 
  - Доработайте ingress.yaml, чтобы можно было с помощью тестов проверить создание событий
  - Выполните дальшейшие шаги для поднятия кластера:

  1. Создайте namespace:
  ```bash
  kubectl apply -f src/kubernetes/namespace.yaml
  ```
  2. Создайте секреты и переменные
  ```bash
  kubectl apply -f src/kubernetes/configmap.yaml
  kubectl apply -f src/kubernetes/secret.yaml
  kubectl apply -f src/kubernetes/dockerconfigsecret.yaml
  kubectl apply -f src/kubernetes/postgres-init-configmap.yaml
  ```

  3. Разверните базу данных:
  ```bash
  kubectl apply -f src/kubernetes/postgres.yaml
  ```

  На этом этапе если вызвать команду
  ```bash
  kubectl -n cinemaabyss get pod
  ```
  Вы увидите

  NAME         READY   STATUS    
  postgres-0   1/1     Running   

  4. Разверните Kafka:
  ```bash
  kubectl apply -f src/kubernetes/kafka/kafka.yaml
  ```

  Проверьте, теперь должно быть запущено 3 пода, если что-то не так, то посмотрите логи
  ```bash
  kubectl -n cinemaabyss logs имя_пода (например - kafka-0)
  ```

  5. Разверните монолит:
  ```bash
  kubectl apply -f src/kubernetes/monolith.yaml
  ```
  6. Разверните микросервисы:
  ```bash
  kubectl apply -f src/kubernetes/movies-service.yaml
  kubectl apply -f src/kubernetes/events-service.yaml
  ```
  7. Разверните прокси-сервис:
  ```bash
  kubectl apply -f src/kubernetes/proxy-service.yaml
  ```

  После запуска и поднятия подов вывод команды 
  ```bash
  kubectl -n cinemaabyss get pod
  ```

  Будет наподобие такого

  NAME                              READY   STATUS    

  events-service-7587c6dfd5-6whzx   1/1     Running  

  kafka-0                           1/1     Running   

  monolith-8476598495-wmtmw         1/1     Running  

  movies-service-6d5697c584-4qfqs   1/1     Running  

  postgres-0                        1/1     Running  

  proxy-service-577d6c549b-6qfcv    1/1     Running  

  zookeeper-0                       1/1     Running 

  8. Добавим ingress

  - добавьте аддон
  ```bash
  minikube addons enable ingress
  ```
  ```bash
  kubectl apply -f src/kubernetes/ingress.yaml
  ```
  9. Добавьте в /etc/hosts
  127.0.0.1 cinemaabyss.example.com

  10. Вызовите
  ```bash
  minikube tunnel
  ```
  11. Вызовите https://cinemaabyss.example.com/api/movies
  Вы должны увидеть вывод списка фильмов
  Можно поэкспериментировать со значением   MOVIES_MIGRATION_PERCENT в src/kubernetes/configmap.yaml и убедится, что вызовы movies уходят полностью в новый сервис

  12. Запустите тесты из папки tests/postman
  ```bash
   npm run test:kubernetes
  ```
  Часть тестов с health-чек упадет, но создание событий отработает.
  Откройте логи event-service и сделайте скриншот обработки событий

#### Шаг 3
Добавьте сюда скриншота вывода при вызове https://cinemaabyss.example.com/api/movies и  скриншот вывода event-service после вызова тестов.


## Задание 4
Для простоты дальнейшего обновления и развертывания вам как архитектуру необходимо так же реализовать helm-чарты для прокси-сервиса и проверить работу 

Для этого:
1. Перейдите в директорию helm и отредактируйте файл values.yaml

```yaml
# Proxy service configuration
proxyService:
  enabled: true
  image:
    repository: ghcr.io/db-exp/cinemaabysstest/proxy-service
    tag: latest
    pullPolicy: Always
  replicas: 1
  resources:
    limits:
      cpu: 300m
      memory: 256Mi
    requests:
      cpu: 100m
      memory: 128Mi
  service:
    port: 80
    targetPort: 8000
    type: ClusterIP
```

- Вместо ghcr.io/db-exp/cinemaabysstest/proxy-service напишите свой путь до образа для всех сервисов
- для imagePullSecret проставьте свое значение (скопируйте из конфигурации kubernetes)
  ```yaml
  imagePullSecrets:
      dockerconfigjson: ewoJImF1dGhzIjogewoJCSJnaGNyLmlvIjogewoJCQkiYXV0aCI6ICJaR0l0Wlhod09tZG9jRjl2UTJocVZIa3dhMWhKVDIxWmFVZHJOV2hRUW10aFVXbFZSbTVaTjJRMFNYUjRZMWM9IgoJCX0KCX0sCgkiY3JlZHNTdG9yZSI6ICJkZXNrdG9wIiwKCSJjdXJyZW50Q29udGV4dCI6ICJkZXNrdG9wLWxpbnV4IiwKCSJwbHVnaW5zIjogewoJCSIteC1jbGktaGludHMiOiB7CgkJCSJlbmFibGVkIjogInRydWUiCgkJfQoJfSwKCSJmZWF0dXJlcyI6IHsKCQkiaG9va3MiOiAidHJ1ZSIKCX0KfQ==
  ```

2. В папке ./templates/services заполните шаблоны для proxy-service.yaml и events-service.yaml (опирайтесь на свою kubernetes конфигурацию - смысл helm'а сделать шаблоны для быстрого обновления и установки)

```yaml
template:
    metadata:
      labels:
        app: proxy-service
    spec:
      containers:
       Тут ваша конфигурация
```

3. Проверьте установку
Сначала удалим установку руками

```bash
kubectl delete all --all -n cinemaabyss
kubectl delete  namespace cinemaabyss
```
Запустите 
```bash
helm install cinemaabyss .\src\kubernetes\helm --namespace cinemaabyss --create-namespace
```
Если в процессе будет ошибка
```code
[2025-04-08 21:43:38,780] ERROR Fatal error during KafkaServer startup. Prepare to shutdown (kafka.server.KafkaServer)
kafka.common.InconsistentClusterIdException: The Cluster ID OkOjGPrdRimp8nkFohYkCw doesn't match stored clusterId Some(sbkcoiSiQV2h_mQpwy05zQ) in meta.properties. The broker is trying to join the wrong cluster. Configured zookeeper.connect may be wrong.
```

Проверьте развертывание:
```bash
kubectl get pods -n cinemaabyss
minikube tunnel
```

Потом вызовите 
https://cinemaabyss.example.com/api/movies
и приложите скриншот развертывания helm и вывода https://cinemaabyss.example.com/api/movies


# Задание 5
Компания планирует активно развиваться и для повышения надежности, безопасности, реализации сетевых паттернов типа Circuit Breaker и канареечного деплоя вам как архитектору необходимо развернуть istio и настроить circuit breaker для monolith и movies сервисов.

```bash

helm repo add istio https://istio-release.storage.googleapis.com/charts
helm repo update

helm install istio-base istio/base -n istio-system --set defaultRevision=default --create-namespace
helm install istio-ingressgateway istio/gateway -n istio-system
helm install istiod istio/istiod -n istio-system --wait

helm install cinemaabyss .\src\kubernetes\helm --namespace cinemaabyss --create-namespace

kubectl label namespace cinemaabyss istio-injection=enabled --overwrite

kubectl get namespace -L istio-injection

kubectl apply -f .\src\kubernetes\circuit-breaker-config.yaml -n cinemaabyss

```

Тестирование

# fortio
```bash
kubectl apply -f https://raw.githubusercontent.com/istio/istio/release-1.25/samples/httpbin/sample-client/fortio-deploy.yaml -n cinemaabyss
```

# Get the fortio pod name
```bash
FORTIO_POD=$(kubectl get pod -n cinemaabyss | grep fortio | awk '{print $1}')

kubectl exec -n cinemaabyss $FORTIO_POD -c fortio -- fortio load -c 50 -qps 0 -n 500 -loglevel Warning http://movies-service:8081/api/movies
```
Например,

```bash
kubectl exec -n cinemaabyss fortio-deploy-b6757cbbb-7c9qg  -c fortio -- fortio load -c 50 -qps 0 -n 500 -loglevel Warning http://movies-service:8081/api/movies
```

Вывод будет типа такого

```bash
IP addresses distribution:
10.106.113.46:8081: 421
Code 200 : 79 (15.8 %)
Code 500 : 22 (4.4 %)
Code 503 : 399 (79.8 %)
```
Можно еще проверить статистику

```bash
kubectl exec -n cinemaabyss fortio-deploy-b6757cbbb-7c9qg -c istio-proxy -- pilot-agent request GET stats | grep movies-service | grep pending
```

И там смотрим 

```bash
cluster.outbound|8081||movies-service.cinemaabyss.svc.cluster.local;.upstream_rq_pending_total: 311 - столько раз срабатывал circuit breaker
You can see 21 for the upstream_rq_pending_overflow value which means 21 calls so far have been flagged for circuit breaking.
```

Приложите скриншот работы circuit breaker'а

Удаляем все
```bash
istioctl uninstall --purge
kubectl delete namespace istio-system
kubectl delete all --all -n cinemaabyss
kubectl delete namespace cinemaabyss
```
