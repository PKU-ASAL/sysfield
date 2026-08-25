ALTER TABLE access_profiles RENAME COLUMN profile TO legacy_profile;
ALTER TABLE access_profiles ADD COLUMN secret_ref text;
UPDATE access_profiles SET consumed_at=COALESCE(consumed_at,now()), legacy_profile='';
