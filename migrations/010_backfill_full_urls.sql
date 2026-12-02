UPDATE dimension_daily d
JOIN sites s ON s.id=d.site_id
SET d.dimension_key=CONVERT(CONCAT('http://', s.domain, d.dimension_key) USING binary)
WHERE d.dimension='page'
  AND CAST(d.dimension_key AS CHAR) LIKE '/%';

UPDATE dimension_daily d
SET d.dimension_key=CONVERT(CONCAT('http://', d.dimension_key) USING binary),
    d.label=CONCAT('http://', d.label)
WHERE d.dimension IN ('host','source_domain')
  AND CAST(d.dimension_key AS CHAR) NOT LIKE '%://%';

UPDATE dimension_daily d
SET d.dimension_key=CONVERT(CONCAT('http://', d.dimension_key) USING binary)
WHERE d.dimension='source_path'
  AND CAST(d.dimension_key AS CHAR) LIKE '/%';
