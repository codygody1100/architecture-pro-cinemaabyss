# Helm-чарт CinemaAbyss

Чарт устанавливает Proxy, Events, Movies, монолит, PostgreSQL, Kafka и ZooKeeper. Все внешние API проходят через Proxy. По умолчанию чтение фильмов направляется в Movies, запись остаётся в монолите.

## Требования

- Helm 3; проверено на **3.19.0**, Kubernetes **1.34.3**, Minikube с 4 CPU / 6 GiB RAM.
- Linux/amd64-узлы: образы приложений из задания 3 собраны для этой платформы.
- Default StorageClass для PVC и ingress controller класса `nginx` для HTTPS.
- TLS Secret `cinemaabyss-tls` в namespace приложения.

Четыре образа приложений публичны в GHCR и закреплены тегом `sha-66a775fefdee0f3db99696bb5d528174319d0449` успешной сборки задания 3. Вход в registry не нужен, `imagePullSecrets: []`. Для другого registry можно указать существующие секреты: `imagePullSecrets: [{name: registry-secret}]`.

Namespace берётся из `.Release.Namespace`. Имена сервисов фиксированы для совместимости с проектом: **один релиз на namespace**. Разные namespace изолируют установки.

## Чистая установка

Команды выполняются из корня репозитория с kubeconfig учебного кластера. Для локального стенда задания 3 в PowerShell задайте `$env:KUBECONFIG = Join-Path $PWD 'tmp/task3/kubeconfig'`.

Далее используется `helm` из PATH. В текущей рабочей копии CLI также доступен по пути `./tmp/task4/bin/windows-amd64/helm.exe`. Для новой копии установите его по [официальной инструкции](https://helm.sh/docs/v3/intro/install/); `tmp/` не входит в Git.

Для локального CA и сертификата выполните раздел **TLS** в [инструкции задания 3](../../../docs/task3/README.md#tls). Namespace и Secret создаются до установки:

```bash
kubectl create namespace cinemaabyss --dry-run=client -o yaml | kubectl apply -f -
kubectl -n cinemaabyss create secret tls cinemaabyss-tls --cert=tmp/task3/certs/tls.crt --key=tmp/task3/certs/tls.key --dry-run=client -o yaml | kubectl apply -f -
helm lint ./src/kubernetes/helm --strict
helm install cinemaabyss ./src/kubernetes/helm --namespace cinemaabyss --create-namespace --wait --timeout 5m
helm test cinemaabyss --namespace cinemaabyss --logs --timeout 2m
kubectl get pods,svc,ingress,pvc -n cinemaabyss
```

Если ingress controller ещё не установлен, в Minikube включите `minikube -p cinemaabyss addons enable ingress` и дождитесь готовности controller. TLS Secret не управляется чартом, его имя задаётся через `ingress.tls.secretName`. Для проверки внутренних API без ingress используйте отдельный namespace и `--set ingress.enabled=false`, затем `helm test`.

Тест обращается к Proxy, читает фильмы и проверяет готовность Events. Pod теста сохраняется для просмотра логов и заменяется при следующем запуске.

## Переход с задания 3

В текущем локальном кластере перевод под Helm уже выполнен. Используйте `helm upgrade` для дальнейших изменений. Если ресурсы созданы вручную и Helm-релиза ещё нет, передать владение в Helm 3.19 можно так:

```bash
helm upgrade --install cinemaabyss ./src/kubernetes/helm --namespace cinemaabyss --take-ownership --wait --timeout 5m
```

Команда проверена на манифестах задания 3: имена и selectors совместимы, PVC и данные сохраняются. Передача владения применяется только к ресурсам этого приложения в выбранном namespace. Удаление namespace для перехода не требуется.

## HTTPS и Postman

В Windows с Minikube Docker driver запустите port-forward в отдельном терминале:

```bash
kubectl -n ingress-nginx port-forward service/ingress-nginx-controller 443:443 80:80 --address=127.0.0.1
```

Если port-forward задания 3 уже работает, повторный запуск не нужен. Проверка в PowerShell:

```powershell
curl.exe --ssl-revoke-best-effort --cacert tmp/task3/certs/ca.crt --resolve cinemaabyss.example.com:443:127.0.0.1 -i https://cinemaabyss.example.com/api/movies
Push-Location tests/postman
npm.cmd ci
npm.cmd run test:kubernetes -- --resolve cinemaabyss.example.com=127.0.0.1 --ssl-extra-ca-certs ../../tmp/task3/certs/ca.crt
Pop-Location
```

Ожидаются HTTP `200`, `X-Backend: movies` и JSON со списком фильмов. Проверяются имя сервера и цепочка TLS. `--ssl-revoke-best-effort` нужен Windows Schannel для локального CA без сервера проверки отзыва; curl с OpenSSL обходится без него. `--resolve` действует только на команду. Браузеру отдельно нужны разрешение локального домена и доверие CA.

## Обновление

```bash
helm upgrade cinemaabyss ./src/kubernetes/helm -n cinemaabyss --reuse-values --set config.moviesMigrationPercent=0 --wait --timeout 5m
# GET /api/movies: X-Backend: monolith
helm upgrade cinemaabyss ./src/kubernetes/helm -n cinemaabyss --reuse-values --set config.moviesMigrationPercent=100 --wait --timeout 5m
# GET /api/movies: X-Backend: movies
helm history cinemaabyss -n cinemaabyss
```

Checksum-аннотации ConfigMap и Secret в Deployment автоматически меняют pod template при обновлении конфигурации. Отдельный `kubectl rollout restart` не нужен. Во время rollout реплики временно могут использовать разные значения. Proxy имеет две реплики, `maxUnavailable: 0`, `maxSurge: 1`.

| Параметр | Назначение |
| --- | --- |
| `proxyService.*`, `eventsService.*` | enabled, image, replicas, service, resources |
| `monolith.*`, `moviesService.*` | Настройки остальных приложений |
| `config.moviesMigrationPercent` | Целое 0–100: доля чтений Movies при gradualMigration=true |
| `config.gradualMigration` | Boolean; false завершает миграцию чтения независимо от процента |
| `config.moviesWriteBackend` | Владелец записи: monolith или movies |
| `config.kafkaBrokers`, `config.kafkaGroupId` | Broker и consumer group Events |
| `ingress.host`, `ingress.className`, `ingress.tls.*` | Домен, класс ingress, существующий TLS Secret |
| `database.password` | Пароль обычной строкой, сохраняется в Secret |
| `database.persistence.enabled` | PVC PostgreSQL или emptyDir для временного стенда |
| `kafka.persistence.enabled`, `zookeeper.persistence.enabled` | PVC или emptyDir для Kafka/ZooKeeper |

Схема values отклоняет недопустимые проценты, порты, число реплик и владельца записи. Также отклоняются включённый ingress без Proxy и Kafka без ZooKeeper.

## Данные и ограничения

Монолит и Movies ожидают PostgreSQL через initContainer. Readiness Events зависит от Kafka; TCP liveness проверяет процесс. Kafka использует heap 512 MiB и replication factor 1, включая consumer offsets. ZooKeeper сохраняет данные по фактическому пути `/opt/zookeeper-3.4.13/data`.

Это учебная конфигурация без отказоустойчивого кластера PostgreSQL/Kafka. Поддерживается по одной реплике Kafka и ZooKeeper; увеличение отклоняется схемой. Пароль по умолчанию предназначен для учебного стенда. Изменение пароля в Helm не меняет пароль уже инициализированного PostgreSQL: ротация выполняется отдельно.

При `helm uninstall` PVC Kafka и ZooKeeper сохраняются через `helm.sh/resource-policy: keep`, PostgreSQL сохраняет PVC StatefulSet. Данные Kafka и ZooKeeper сохраняйте или сбрасывайте вместе: очистка только ZooKeeper приводит к несовпадению cluster ID с брокером. Удаление namespace удаляет и PVC. Init SQL выполняется только для пустого хранилища PostgreSQL.

Фактические результаты проверки — в [docs/task4](../../../docs/task4/README.md).

## Istio (задание 5)

`istio.enabled: true` включает native Envoy sidecars для четырёх Deployment приложений и тестового Pod. Сначала установите Istio; нужен Kubernetes ≥ 1.29 с включёнными native sidecars. Значение по умолчанию — `false`. Для инфраструктурных StatefulSet инъекция явно выключена. Инструкция установки и проверка Fortio приведены в [задании 5](../../../Project_template.md#задание-5-istio-и-circuit-breaker).
