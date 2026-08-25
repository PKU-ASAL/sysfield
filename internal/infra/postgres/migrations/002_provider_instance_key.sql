ALTER TABLE sandboxes ADD COLUMN provider_instance_key text;

CREATE UNIQUE INDEX sandboxes_provider_instance_key
    ON sandboxes (provider, provider_instance_key)
    WHERE provider_instance_key IS NOT NULL;
