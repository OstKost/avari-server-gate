# Система и потоки данных

- [Границы системы](overview.md) — Web и TMA обращаются к CP, а composition root Gate и CP разделены по границам пакетов.
- [Доставка операции](operations.md) — ProcessOnce получает пачку операций с lease, расписание задаёт background.OutboxLoop.
