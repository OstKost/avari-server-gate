# Контракты и инварианты

- [Доступ и выдача секретов](security.md) — Доступ к Gate ограничен loopback и токеном из файла с режимом 0600; секреты выдаются отдельно с no-store.
- [Границы OpenAPI](api.md) — api/openapi.yaml описывает управление Gate и каскадами, api/protocols.yaml — канонический каталог.
- [Поддержка маршрутов](protocols.md) — Общий Credential API поддерживает mieru, hy2 и awg для direct и cascade; direct-only протоколы не получают cascade.
- [Владение файлами Gate](state.md) — Состояние credentials и каскадов хранится раздельно, писатели сериализуются platform/lock и platform/sys.
