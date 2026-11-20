FROM docker.1ms.run/library/python:3.12-slim
USER root
RUN python -m venv /opt/cowrie-venv && /opt/cowrie-venv/bin/pip install --no-cache-dir cowrie==3.1.1 && /opt/cowrie-venv/bin/pip check
RUN useradd --uid 1001 --create-home --shell /bin/sh cowrie && mkdir -p /srv/cowrie /var/lib/honeypot && chown cowrie:cowrie /srv/cowrie /var/lib/honeypot
COPY cowrie/cowrie.cfg /srv/cowrie/etc/cowrie.cfg
COPY cowrie/userdb.txt /srv/cowrie/etc/userdb.txt
COPY cowrie/start.sh /opt/honeypot/start.sh
RUN chmod 755 /opt/honeypot/start.sh && chown -R cowrie:cowrie /srv/cowrie
COPY common/honeypot-health.py /opt/honeypot/health.py
