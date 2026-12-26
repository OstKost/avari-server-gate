-- Короткое техническое имя профиля для имён файлов/импорта в клиентах.
-- Формат: {node}-{proto}-{route}-{dev}{nn}, до 15 ASCII-символов
-- (ограничение AmneziaWG/WireGuard Android: [A-Za-z0-9_=+.-]{1,15}).
-- Отображаемое label остаётся произвольным пользовательским текстом.
ALTER TABLE profiles ADD COLUMN technical_name TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_profiles_user_technical_name ON profiles(user_id, technical_name);
