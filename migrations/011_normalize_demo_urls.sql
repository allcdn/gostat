UPDATE sites
SET domain='demo.gostat.local'
WHERE domain='localhost'
  AND name LIKE '%[demo]';

UPDATE dimension_daily d
JOIN sites s ON s.id=d.site_id
SET d.dimension_key=CONVERT(
  CONCAT('http://', s.domain, SUBSTRING(CAST(d.dimension_key AS CHAR), LENGTH('http://localhost') + 1))
  USING binary
)
WHERE d.dimension IN ('page','source_path')
  AND CAST(d.dimension_key AS CHAR) LIKE 'http://localhost/%';

UPDATE dimension_daily d
SET d.dimension_key=CONVERT(
  CONCAT('http://', SUBSTRING(CAST(d.dimension_key AS CHAR), LENGTH('http://localhost') + 1))
  USING binary
)
WHERE d.dimension IN ('host','source_domain')
  AND CAST(d.dimension_key AS CHAR)='http://localhost';
