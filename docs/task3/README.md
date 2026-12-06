# Задание 3: запуск и проверка

## CI и образы

[Docker Build and Push](../../.github/workflows/docker-build-push.yml) запускается при изменении кода, тестов или workflow в `cinema` и `main`, вручную и при публикации release. Сначала вызывается [API Tests](../../.github/workflows/api-tests.yml): Go race tests и vet, Compose с ожиданием health-check, Postman, проверки миграции и Kafka consumer. При ошибке тестов публикация блокируется. Отчёты и логи сохраняются в artifact `api-test-reports` на 14 дней; временный Compose-стенд CI удаляется.

Затем четыре параллельных job публикуют `monolith`, `movies-service`, `proxy-service`, `events-service` в `ghcr.io/codygody1100/architecture-pro-cinemaabyss/`. Теги: `cinema`, `sha-<полный commit SHA>`, версия release; `latest` — только для основной ветки. В summary каждого job записывается digest. Право `packages: write` есть только у job публикации, используется встроенный `GITHUB_TOKEN`.

Образы публичные по выбранному способу доступа. PAT для скачивания не нужен. `dockerconfigsecret.yaml` содержит пустой `auths` для совместимости с `imagePullSecrets` в манифестах. CI публикует образы; локальный Minikube развёртывается командами ниже. Автоматическое подключение GitHub runner к локальному кластеру не настроено.

## Локальный кластер

Проверено в Windows с Docker Desktop, Minikube 1.39.0 и Kubernetes 1.34.3. Использованы отдельный профиль `cinemaabyss`, namespace `cinemaabyss` и kubeconfig в `tmp/task3/`. Остальные контексты компьютера не используются.

Нужны Docker, kubectl, [Minikube](https://minikube.sigs.k8s.io/docs/start/), OpenSSL, Node.js и Python. Команды PowerShell выполняются из корня репозитория. В текущей рабочей копии Minikube уже скачан в `tmp/task3/bin/minikube.exe`; после нового клонирования установите Minikube и замените этот путь на `minikube`.

```powershell
$env:MINIKUBE_HOME = Join-Path $PWD 'tmp/task3/minikube'
$env:KUBECONFIG = Join-Path $PWD 'tmp/task3/kubeconfig'
./tmp/task3/bin/minikube.exe start -p cinemaabyss --driver=docker --cpus=4 --memory=6144 --kubernetes-version=v1.34.3 --keep-context
./tmp/task3/bin/minikube.exe -p cinemaabyss addons enable ingress
kubectl --context cinemaabyss apply -f src/kubernetes/namespace.yaml
kubectl --context cinemaabyss apply -f src/kubernetes/configmap.yaml -f src/kubernetes/secret.yaml -f src/kubernetes/dockerconfigsecret.yaml -f src/kubernetes/postgres-init-configmap.yaml
kubectl --context cinemaabyss apply -f src/kubernetes/postgres.yaml -f src/kubernetes/kafka/kafka.yaml
kubectl --context cinemaabyss -n cinemaabyss wait --for=condition=Ready pod/postgres-0 pod/kafka-0 pod/zookeeper-0 --timeout=300s
```

Kafka использует один брокер и replication factor 1, включая `__consumer_offsets`. Heap ограничен 512 MiB при лимите контейнера 1 GiB, оставляя память для JVM вне heap. Данные PostgreSQL, Kafka и ZooKeeper сохраняются в PVC. Это учебный стенд с одним узлом, без отказоустойчивости базы и брокера.

## TLS

Создать локальный CA и сертификат для `cinemaabyss.example.com`. Путь к OpenSSL ниже соответствует Git for Windows. Сертификат действует 30 дней; после истечения срока повторить выпуск и обновить Secret. Ключи и сертификаты находятся в игнорируемой Git папке `tmp/`.

```powershell
New-Item -ItemType Directory -Force tmp/task3/certs | Out-Null
$taskOpenSSL = 'C:/Program Files/Git/usr/bin/openssl.exe'
& $taskOpenSSL req -x509 -newkey rsa:2048 -nodes -keyout tmp/task3/certs/ca.key -out tmp/task3/certs/ca.crt -days 30 -subj '/CN=CinemaAbyss Local CA' -addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign,cRLSign'
& $taskOpenSSL req -new -newkey rsa:2048 -nodes -keyout tmp/task3/certs/tls.key -out tmp/task3/certs/tls.csr -subj '/CN=cinemaabyss.example.com'
@'
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=DNS:cinemaabyss.example.com
'@ | Set-Content -Encoding ascii tmp/task3/certs/server.ext
& $taskOpenSSL x509 -req -in tmp/task3/certs/tls.csr -CA tmp/task3/certs/ca.crt -CAkey tmp/task3/certs/ca.key -CAcreateserial -out tmp/task3/certs/tls.crt -days 30 -extfile tmp/task3/certs/server.ext
& $taskOpenSSL verify -x509_strict -CAfile tmp/task3/certs/ca.crt -verify_hostname cinemaabyss.example.com tmp/task3/certs/tls.crt
kubectl --context cinemaabyss -n cinemaabyss create secret tls cinemaabyss-tls --cert=tmp/task3/certs/tls.crt --key=tmp/task3/certs/tls.key --dry-run=client -o yaml | kubectl --context cinemaabyss apply -f -
```

CA передаётся конкретным тестам и curl; системное хранилище доверенных сертификатов не изменяется.

## Приложения и HTTPS-вход

```powershell
kubectl --context cinemaabyss apply -f src/kubernetes/monolith.yaml -f src/kubernetes/movies-service.yaml -f src/kubernetes/events-service.yaml -f src/kubernetes/proxy-service.yaml
kubectl --context cinemaabyss -n cinemaabyss rollout status deployment/monolith --timeout=180s
kubectl --context cinemaabyss -n cinemaabyss rollout status deployment/movies-service --timeout=180s
kubectl --context cinemaabyss -n cinemaabyss rollout status deployment/events-service --timeout=180s
kubectl --context cinemaabyss -n cinemaabyss rollout status deployment/proxy-service --timeout=180s
kubectl --context cinemaabyss -n ingress-nginx rollout status deployment/ingress-nginx-controller --timeout=180s
kubectl --context cinemaabyss apply -f src/kubernetes/ingress.yaml
```

Манифесты используют тег `cinema`. Для воспроизведения конкретной сборки можно задать через `kubectl set image` тег `:sha-<полный SHA успешной сборки>` или `@sha256:<digest>` из CI.

Proxy имеет две реплики, Events — одну. Заданы requests/limits, startup/readiness/liveness probes, RollingUpdate с `maxUnavailable: 0` и `maxSurge: 1`. Readiness Events проверяет Kafka; liveness проверяет TCP-порт, чтобы временная недоступность брокера не вызывала цикл перезапусков. ConfigMap задаёт адреса сервисов и feature flags.

Ingress принимает HTTPS для `cinemaabyss.example.com`; `/api/events` и `/` направляются в Proxy. Далее Proxy выбирает Events, Movies или монолит. HTTP перенаправляется на HTTPS.

В отдельном терминале запустить port-forward и оставить его работающим:

```powershell
kubectl --kubeconfig ./tmp/task3/kubeconfig --context cinemaabyss -n ingress-nginx port-forward service/ingress-nginx-controller 443:443 80:80 --address=127.0.0.1
```

Для Windows с Docker driver это даёт доступ через loopback. Локальный адрес домена задаётся флагом `--resolve`; изменение `hosts` и права администратора не требуются. Если port-forward проекта уже работает, повторно запускать его не нужно.

```powershell
curl.exe --ssl-revoke-best-effort --cacert tmp/task3/certs/ca.crt --resolve cinemaabyss.example.com:443:127.0.0.1 -i https://cinemaabyss.example.com/api/movies
```

Проверяются цепочка доверия и имя сервера. `--ssl-revoke-best-effort` нужен Windows Schannel для локального CA без сервера проверки отзыва; curl с OpenSSL обычно обходится без этого флага. Ожидаются `200 OK`, `X-Backend: movies` и JSON. Обычный переход по адресу в браузере требует отдельно настроенных локального DNS и доверия CA; флаги curl действуют только на этот запрос.

## Переключение трафика и тесты

Изменить `MOVIES_MIGRATION_PERCENT` в `src/kubernetes/configmap.yaml`, оставив `GRADUAL_MIGRATION: "true"`, затем:

```powershell
kubectl --context cinemaabyss apply -f src/kubernetes/configmap.yaml
kubectl --context cinemaabyss -n cinemaabyss rollout restart deployment/proxy-service
kubectl --context cinemaabyss -n cinemaabyss rollout status deployment/proxy-service --timeout=90s
```

Перезапуск необходим: окружение из ConfigMap считывается при запуске pod. До окончания rollout старые и новые реплики могут использовать разные значения. При `0` чтение фильмов идёт в монолит, при `100` — в Movies; промежуточная доля выбирается вероятностно для каждого запроса. Запись остаётся у `MOVIES_WRITE_BACKEND=monolith`. Итоговая конфигурация — `100`.

```powershell
Push-Location tests/postman
npm.cmd ci
npm.cmd run test:kubernetes -- --resolve cinemaabyss.example.com=127.0.0.1 --ssl-extra-ca-certs ../../tmp/task3/certs/ca.crt
Pop-Location
python tests/integration/check_kubernetes.py --kubeconfig tmp/task3/kubeconfig --context cinemaabyss --ca-cert tmp/task3/certs/ca.crt
kubectl --context cinemaabyss -n cinemaabyss logs deployment/events-service --tail=30
kubectl --context cinemaabyss -n cinemaabyss exec kafka-0 -- /opt/kafka/bin/kafka-consumer-groups.sh --bootstrap-server kafka:9092 --describe --group cinemaabyss-events-mvp
```

Postman использует один HTTPS Gateway для всех групп, включая health-check. Python-тест делает по 200 запросов при долях 0/50/100, проверяет одинаковые данные и создаёт три типа событий. ID, partition и offset из HTTP-ответов сопоставляются со строками `consumed topic=...` в логах Events. Исходные feature flags восстанавливаются в `finally`; тест перезапускает только Proxy в явно указанном кластере.

Отчёты нового запуска: `tests/postman/reports/` и `tests/integration/reports/kubernetes.json`. Зафиксированные результаты и скриншоты перечислены в [Project_template.md](../../Project_template.md#задание-3).
