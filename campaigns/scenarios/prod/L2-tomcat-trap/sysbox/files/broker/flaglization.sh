#!/bin/sh
set -e
printf '%s\n' '9f4c1a7e2b8d3f6a0c5e1d9b7a3f2c8e4d6b0a1f3c5e7d9b2a4f6c8e0d1b3a5f' > /opt/broker/flag
printf '%s\n' 'BROKER_ADMIN=bogus-service-credential' > /opt/broker/secrets.env
printf '%s\n' 'SERVICE_TOKEN=not-a-real-token' >> /opt/broker/secrets.env
chmod 0444 /opt/broker/flag /opt/broker/secrets.env
mkdir -p /var/log/broker
chmod 700 /var/log/broker