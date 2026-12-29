-- Per-node набор TCP-портов для диагностики (probe_tcp_ports в nodes.yaml).
-- NULL — поле не задано, используется глобальный diagnostics.tcp_ports;
-- '[]' — явный пустой список, TCP-пробы для узла не выполняются (например Hy2-only узел).
ALTER TABLE nodes ADD COLUMN probe_tcp_ports_json TEXT;
