# Проверка Istio и Circuit Breaker

Проверено 6 декабря 2026 года в 16:31 МСК. Кластер: Minikube `cinemaabyss`, Kubernetes 1.34.3, namespace `cinemaabyss`, Istio 1.30.9, Fortio 1.69.4. Релиз приложения Helm — `cinemaabyss`, chart 0.3.0, revision 4.

Инструкция установки и объяснение параметров — в [задании 5](../../Project_template.md#задание-5-istio-и-circuit-breaker).

## Результаты

| Сервис | Последовательно до | 50 потоков, 500 запросов | Δ pending overflow | Δ active overflow | Последовательно после |
| --- | --- | --- | --- | --- | --- |
| monolith | 20 × HTTP 200 | 6 × 200; 494 × 503 | 280 | 214 | 20 × HTTP 200 |
| movies-service | 20 × HTTP 200 | 10 × 200; 490 × 503 | 317 | 173 | 20 × HTTP 200 |

Envoy подтверждает перегрузку флагом `UO` в access log. Для обеих целей применены пороги `max_connections=1`, `max_pending_requests=1`, `max_requests=1`. Приращения счётчиков относятся к отдельным нагрузочным запускам, а не ко всему времени жизни Pod.

`outlierDetection` настроен отдельно; тест не имитирует серию backend-ошибок и не подтверждает ejection. Лимиты очень малы для демонстрации, поэтому доля 503 не характеризует производительность приложения.

## Артефакты

- [Сводный JSON](results/summary.json).
- Вывод Fortio: [monolith](results/monolith-load.txt), [movies-service](results/movies-service-load.txt).
- JSON Fortio: [monolith](results/monolith-load.json), [movies-service](results/movies-service-load.json).
- Счётчики: [monolith до](results/monolith-load-before.txt) / [после](results/monolith-load-after.txt); [movies до](results/movies-service-load-before.txt) / [после](results/movies-service-load-after.txt).
- Реальная конфигурация Envoy: [monolith](results/monolith-config.json), [movies-service](results/movies-service-config.json).
- [Примеры access log 503 UO](results/envoy-overflow-sample.txt).
- [Скриншот статистики](circuit-breaker-statistics.png) и [HTML с сохранённым выводом](statistics.html). HTML отображает выдержки из фактического вывода команд и разницу снятых счётчиков; скриншот сделан из этого локального отчёта в Chrome.
- [???????? Envoy ??? retry policy](results/routes.json), [????????? Pod](results/pods.txt).
- [Postman JUnit](results/postman-junit.xml): 22 запроса, 42 assertions, без ошибок.

`baseline` и `recovery` в именах файлов обозначают последовательные запросы до и после нагрузки. `load` — нагрузку в 50 потоков. Файлы `*-before.txt` и `*-after.txt` содержат метрики исходящего кластера на Envoy Fortio; статистический префикс нормализован удалением разделителя `;` перед именем метрики.

Повторная проверка без перезаписи приложенных результатов:

```powershell
python tests/integration/check_circuit_breaker.py --kubeconfig tmp/task3/kubeconfig --context cinemaabyss --output tmp/task5/results
```

Дополнительно выполнены Helm lint с выключенным и включённым Istio, `helm test --logs` (Succeeded) и HTTPS GET `/api/movies` (200, `X-Backend: movies`). Приложения готовы (`2/2` с Envoy), Kafka/PostgreSQL/ZooKeeper работают без sidecar (`1/1`).
