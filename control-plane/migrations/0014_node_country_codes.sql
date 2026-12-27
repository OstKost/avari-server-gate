-- Заполняем отсутствующие коды стран для узлов, добавленных без country
-- (пустое значение или placeholder XX). Существующие явные коды не меняем.
UPDATE nodes
SET country = CASE slug
    WHEN 'bree' THEN 'DE'
    WHEN 'isengard' THEN 'DE'
    WHEN 'fangorn' THEN 'CZ'
    WHEN 'rivendell' THEN 'RO'
END
WHERE slug IN ('bree', 'isengard', 'fangorn', 'rivendell')
  AND (country IS NULL OR TRIM(country) = '' OR UPPER(TRIM(country)) = 'XX');
