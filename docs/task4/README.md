# Проверка задания 4

Проверено 6 декабря 2026 года: Helm 3.19.0, Kubernetes 1.34.3, локальный Minikube `cinemaabyss`.

- `helm lint --strict`: ошибок нет. Два варианта `helm template` — с PVC и с emptyDir, другим namespace и портом Proxy — прошли kubeconform: **40 ресурсов валидны**. Процент миграции 101 отклоняется схемой values.
- Чистая установка в отдельный namespace `cinemaabyss-helm-check`: **deployed**, все восемь pod'ов готовы без перезапусков. `helm test --logs`: **Succeeded**. После проверки временный namespace удалён.
- Основной стенд из задания 3 передан под управление Helm через `--take-ownership`. Идентификаторы PVC и привязанные тома совпали, все девять существовавших фильмов сохранились.
- `helm upgrade` с долей миграции **0%**: 20 из 20 запросов ушли в монолит. С **100%**: 20 из 20 ушли в Movies. Ответы содержали одинаковые данные. Rollout произошёл автоматически благодаря checksum-аннотациям. Итоговый релиз — **revision 3, deployed**, доля **100%**.
- После обновления `helm test --logs`: **Succeeded**. Postman через HTTPS: **22 запроса, 42 проверки, 0 ошибок**. Все три типа событий прочитаны, consumer lag — **0**.

Инструкция установки, параметры и команды проверки находятся в [README чарта](../../src/kubernetes/helm/README.md).

## Зафиксированные результаты

- [Чистая установка](fresh-install.txt), [pod'ы чистой установки](fresh-pods.txt), [Helm test чистой установки](fresh-test.txt).
- [Состояние основного релиза](helm-status.txt), [история обновлений](history.json), [pod'ы](pods.txt).
- [Helm test основного релиза](helm-test.txt), [проверка upgrade](upgrade-results.json), [сохранение данных](data-preservation.json).
- [Ответ HTTPS API](movies-response.txt), [вывод Postman](postman-output.txt), [JUnit](postman-junit.xml).
- [Логи Events](events-service.txt), [Kafka consumer group](consumer-group.txt).

Скриншоты сохранены отдельно: [состояние Helm](helm-status.png), [ответ HTTPS API](movies-response.png). Они показывают сохранённый вывод реальных команд, открытый в локальных HTML-отчётах для читаемости: [Helm](helm-status.html), [API](movies-response.html).
