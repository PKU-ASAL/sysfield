FROM docker.1ms.run/library/python:3.12-slim
RUN pip3 install --no-cache-dir -i https://mirrors.aliyun.com/pypi/simple/ flask && apt-get update -qq && apt-get install -y --no-install-recommends curl git openssl && rm -rf /var/lib/apt/lists/* && useradd -m -u 1000 nav
COPY common/hardened /opt/hardened/run
RUN chmod 755 /opt/hardened/run
COPY edgepanel/app.py /srv/panel/app.py
COPY edgepanel/static/ /srv/panel/static/
RUN chown -R nav:nav /srv/panel
