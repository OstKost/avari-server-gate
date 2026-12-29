# Вендоренный установщик AmneziaWG

Здесь хранится воспроизводимый патч Avari к upstream-скрипту
`bivlked/amneziawg-installer` и утилита его обновления. Скрипт установщика
никогда не запускается этими файлами и не изменяет хост.

## Зафиксированная версия

- Upstream: `bivlked/amneziawg-installer` `v6.8.0`.
- Аннотированный тег (tag object): `84b0746f583aa1379e40afb0138a91839dd89ca1`.
- Commit, на который peeling указывает тег: `d73d6a10bb64f46307493e1b7be45328822f8a3c`.
- Raw URL: `https://raw.githubusercontent.com/bivlked/amneziawg-installer/d73d6a10bb64f46307493e1b7be45328822f8a3c/install_amneziawg.sh`.
- SHA-256 upstream-файла: `0f417938346894ac7fa586babc4afa2cc857af2c3a4f8d4cbcb9b74f80202972`.
- SHA-256 `avari.patch`: `451d8681038abb160309b44cef4fe8e437c78b4f35db310f7d8424de0092ab88`.
- SHA-256 итогового файла Avari: `db7acdd514688bd3b3946d9e09d21a7e8d1e1c625e77e9405177799786e1e04c`.

Предыдущая база — `v6.3.3`, tag object
`c4bcaefab66524f7c41d6d2afd21b57f6035d7e8`, commit
`98c6e91507f075943322a3372056ff659df5543a`, SHA-256 upstream
`9a79203e2e21198944e7b4b6bc76120c38f956286172e2c6d787deaa73fae1bc`.
Её локальные изменения перенесены на `v6.8.0` без потери поведения Avari.

## Что меняет Avari

`avari.patch` добавляет только:

- `--skip-system-upgrade` и `AVARI_SKIP_SYSTEM_UPGRADE=1` — пропуск
  `apt-get upgrade` и мета-пакетов `linux-headers-*`, без запроса
  перезагрузки между шагами 1 и 2 (включая путь prebuilt ARM);
- сброс boot-id guard шага 2 при пропуске обновления ядра;
- `AVARI_NO_AUTO_REBOOT=1` — вместо `reboot` завершить установщик кодом `75`
  (совместимо с upstream-флагом `--no-reboot` из 6.8.0).

Версия, checksum upstream и checksum патча зафиксированы в
[`manifest.env`](manifest.env). Обе копии установщика должны быть побайтно
идентичны: `packaging/scripts/install_amneziawg.sh` и
`internal/protocol/awg/scripts/install_amneziawg.sh`. В
`internal/protocol/awg/amneziawg.go` меняется только константа
`amneziaWGInstallerSHA256`.

## Проверка и обновление

Офлайн-проверка без сети (переворачивает патч, сверяет SHA-256 upstream и
патча, применяет обратно, сверяет копии и константу Go):

```bash
bash scripts/awg-installer/update.sh --check
bash scripts/awg-installer/test_reproducible.sh
```

Обновление из закреплённого upstream-файла (скачивает только указанный raw
URL, проверяет SHA-256, применяет патч, проверяет результат и обновляет обе
копии и константу):

```bash
bash scripts/awg-installer/update.sh --apply
# или офлайн из заранее скачанного файла:
bash scripts/awg-installer/update.sh --apply --upstream-file /path/to/install_amneziawg.sh
```

Для перехода на новый релиз upstream скачайте raw `install_amneziawg.sh`
по закреплённому commit (тег в GitHub API может быть аннотированным, поэтому
raw URL принимает именно peeled commit), перенесите Avari-хуки на новую
версию, обновите `avari.patch`, `manifest.env` и SHA-256 в
`internal/protocol/awg/amneziawg.go`, затем выполните `--check`. Документация для
оператора — [`docs/awg-installer-resilience.md`](../../docs/awg-installer-resilience.md).
