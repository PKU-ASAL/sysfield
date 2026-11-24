-- Where a worker's own Blackbox (the external service probe of the SLA page) listens, on its management address.
-- NULL means the worker has no SLA probe (it does not run the observe services, or it joined before this column):
-- the SLA collector skips it. It is an address, not a secret, so it stays out of the encrypted blob.
ALTER TABLE workers ADD COLUMN blackbox_url text;
