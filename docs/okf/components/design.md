---
type: "Component"
title: "Дизайн-система"
status: stable
generated: { by: "process:codex", at: "2026-12-28T20:20:11Z" }
verified: { by: "process:codex", at: "2026-12-31T08:45:26Z" }
sources:
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/web/src/ds/ui.tsx"
  - resource: "https://github.com/OstKost/avari-server-gate/blob/master/web/README.md"
---
# Дизайн-система

Единственный рантайм-источник дизайн-системы — `web/src/ds` (токены, шрифты, ассеты, CSS и React-компоненты); приложение импортирует только его. Бывший `design-system/` перенесён в `docs/design/` как исторический архив HTML-прототипов с пометкой статуса; общие `tokens.css`/`base.css`/`fonts.css`/`hub.css`/`motion-lab.css`, шрифты и ассеты в архиве подключены символическими ссылками на `web/src/ds`, а `web/tests/design-system.test.ts` проверяет отсутствие дублей и расхождение токенов (включая негативный сценарий). Исторические планы и отчёты вне прототипов находятся в `docs/archive/` (вне OKF-бандла); актуальная навигация — `docs/README.md`. При изменении общих элементов проверь темы, клавиатурное управление и отображение в кабинете, админке и TMA.

См. [Матрица изменений](../development/checks.md).

Мобильная навигация админки использует левую панель Sheet. Инспектор на узких экранах использует нижнюю панель. Sheet удерживает клавиатурный фокус и возвращает его при закрытии. Ссылки переключателя инфраструктуры используют общий анимируемый индикатор.
