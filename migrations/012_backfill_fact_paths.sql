UPDATE sessions s
JOIN sites st ON st.id=s.site_id
SET s.entry_path=CONCAT('http://', st.domain, s.entry_path)
WHERE s.entry_path LIKE '/%';

UPDATE sessions s
JOIN sites st ON st.id=s.site_id
SET s.exit_path=CONCAT('http://', st.domain, s.exit_path)
WHERE s.exit_path LIKE '/%';

UPDATE page_views p
JOIN sites st ON st.id=p.site_id
SET p.path=CONCAT('http://', st.domain, p.path)
WHERE p.path LIKE '/%';

UPDATE page_views p
SET p.source_path=CONCAT('http://', p.source_domain, p.source_path)
WHERE p.source_path LIKE '/%'
  AND p.source_domain <> '';

UPDATE click_facts c
JOIN sites st ON st.id=c.site_id
SET c.page_path=CONCAT('http://', st.domain, c.page_path)
WHERE c.page_path LIKE '/%';
