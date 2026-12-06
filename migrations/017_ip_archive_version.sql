ALTER TABLE ip_sketches
  DROP PRIMARY KEY,
  ADD PRIMARY KEY (site_id,bucket_date,algorithm,precision_bits,secret_version);
