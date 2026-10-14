FROM docker.1ms.run/clamav/clamav:latest
USER root
RUN apk add --no-cache python3 --repository http://mirrors.aliyun.com/alpine/v3.21/main --allow-untrusted  && mkdir -p /run/clamav /var/lib/ws-fmon /srv/fmon  && chown -R clamav:clamav /run/clamav /var/lib/ws-fmon
COPY clamav/clamd.conf /etc/clamav/clamd.conf
COPY clamav/webshell.ndb /var/lib/clamav/webshell.ndb
COPY clamav/fmon.py /srv/fmon/fmon.py
COPY common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh /srv/fmon/fmon.py && chown -R clamav:clamav /srv/fmon && chmod 644 /var/lib/clamav/webshell.ndb && chown clamav:clamav /var/lib/clamav/webshell.ndb
USER root
EXPOSE 3311

HEALTHCHECK --interval=20s --timeout=5s --start-period=180s --retries=5 CMD python3 -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:3311/PING', timeout=3)"
