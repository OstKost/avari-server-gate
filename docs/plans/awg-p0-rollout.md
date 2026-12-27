# Обновление AWG Direct и Cascade

Обновление Gate добавляет IPv6-маршрут в скачиваемые профили. Фильтр
`avari_awg_guard` изолирует клиентов и служебные сети. На Entry он разрешает
выход Cascade через межсерверные туннели либо через WAN с меткой RU split.
Unit загрузки RU-сетей возвращается в `inactive` после выполнения, чтобы
systemd мог запускать его по таймеру повторно.

## Подготовка

1. Соберите Gate для архитектуры узла. Сохраните SHA-256 локальной сборки и
   сверьте её с копией на узле.
2. Отрендерите конфигурацию узла через `ops/launch/render_configs.py`.
   Создайте на узле свежий каталог релиза с владельцем root и правами 0700.
   Поместите туда бинарник `avari-server-gate`, `ops/launch/apply_awg_p0.sh`
   и отрендеренный `rootfs` со следующими файлами.

   | Узлы | Файлы относительно `rootfs` |
   | --- | --- |
   | Все | `etc/avari-cascade/awg-guard.nft`, `etc/systemd/system/avari-awg-guard.service`, `etc/systemd/system/awg-quick@awg0.service.d/guard.conf` |
   | Entry | `usr/local/sbin/avari-ru-list-load`, `etc/systemd/system/avari-ru-list.service`, `etc/systemd/system/avari-ru-list.timer` |

3. Зафиксируйте активные сервисы узла, текущий Exit и наличие резервного Exit.
   Сверьте SSH host keys по инвентарю. Для каждого узла выполните `check`
   и подтвердите рабочий маршрут с внешней Linux-точки с AmneziaWG 3.1.
   Для Mirkwood проверьте Direct и Cascade. Клиент для Direct-проверки
   Mithlond — Isengard, для Mirkwood — Moria.

   ```bash
   python3 ops/launch/awg_smoke.py mithlond direct --client isengard --baseline
   python3 ops/launch/awg_smoke.py mirkwood cascade --client moria --baseline
   ```

   `--baseline` принимает старый профиль с маршрутом только IPv4. Проверка
   создаёт временный managed-профиль, сверяет внешний IPv4 и подтверждает
   отзыв профиля. При ошибке ищите конкретный этап в выводе. Если отзыв
   не подтверждён, проверьте credential по ID из вывода и отзовите его до
   следующего обновления.

## Применение и откат

Обновляйте по одному узлу. Начните с Mithlond, затем обновите Narsil,
Angmar, Entmoot и Rivendell. После них обновите Bree, Dolguldur, Isengard
и Fangorn. Если активный Exit изменился, поставьте его последним среди
Exit. При активном Fangorn учитывайте его зависимость от Isengard.
Обновите Mirkwood последним.

На каждом узле от root выполните команды ниже, указав свой каталог релиза.

```bash
stage=/root/awg-p0-RELEASE
bash "$stage/apply_awg_p0.sh" check "$stage"
bash "$stage/apply_awg_p0.sh" apply "$stage"
```

Сценарий сохраняет предыдущие файлы в `previous` и сверяет состав peer при
применении и откате. После обновления повторите AWG smoke с той же точки
без `--baseline`. Сверьте активные unit, ответ Gate, nftables, активный Exit
и таблицу 2199. На Entry проверьте journal `avari-ru-list.service` и время
следующего вызова таймера. После успешного запуска загрузчик будет `inactive`,
а таймер — `active`. Наблюдайте за Mithlond и Mirkwood по пять минут,
за остальными узлами по две минуты.

При новой регрессии остановите обновление и выполните на затронутом узле
`bash "$stage/apply_awg_p0.sh" rollback "$stage"`. Повторите исходную
проверку сервисов и AWG. Для повторного применения создайте свежий каталог
релиза и сохраните предыдущую копию. Сценарии удаления маршрутов и правил
проверяйте на Linux-стенде через `ops/launch/check_awg_guard_linux.py`.
`ops/launch/check_awg_ipv6_linux.sh` проверяет на Linux с AmneziaWG, что
IPv4 проходит через туннель, а IPv6 захватывается при рабочем прямом маршруте.

После приёмки всех Gate соберите и опубликуйте ЛК и Telegram Mini App с
`VITE_AWG_IPV6_ROLLOUT_AT`, равным времени завершения обновления Gate в UTC
в формате ISO 8601. Сохраните предыдущую статику Moria для отката. Проверьте
обе точки входа и повторное скачивание ранее выданного AWG-профиля. Для
активации обновлённого маршрута пользователь повторно импортирует конфиг
на каждом устройстве. Серверные peer и ключи пользователя сохраняются.
