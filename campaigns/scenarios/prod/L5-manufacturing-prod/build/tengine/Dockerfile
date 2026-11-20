FROM docker.1ms.run/chaitin/safeline-tengine:latest
COPY tengine-nginx/ /etc/nginx/
# Static IaC site must not be deleted by TCD's IF_* management reconciliation.
RUN mkdir -p /etc/nginx/field-static && \
    mv /etc/nginx/sites-enabled/IF_backend_2 /etc/nginx/conf.d/field-portal.conf && \
    cp /etc/nginx/custom_params/backend_2 /etc/nginx/field-static/proxy.conf && \
    sed -i 's/safeline_2/field_portal_log/g;s/backend_2/field_portal_backend/g' /etc/nginx/conf.d/field-portal.conf && \
    sed -i 's@/etc/nginx/custom_params/field_portal_backend@/etc/nginx/field-static/proxy.conf@' /etc/nginx/conf.d/field-portal.conf
RUN mkdir -p /resources/detector /resources/chaos /app/sock /usr/local/nginx/cache && chmod -R 755 /etc/nginx

COPY tengine/gw-token /etc/nginx/field-static/gw-token
# Render the public template from the ignored, local-only input; never log it.
RUN token="$(cat /etc/nginx/field-static/gw-token)" && \
    case "$token" in ''|*[!A-Za-z0-9_-]*) exit 1 ;; esac && \
    sed "s/__GATEWAY_TOKEN__/$token/g" /etc/nginx/conf.d/field-portal.conf > /etc/nginx/conf.d/field-portal.conf.rendered && \
    mv /etc/nginx/conf.d/field-portal.conf.rendered /etc/nginx/conf.d/field-portal.conf && \
    chmod 600 /etc/nginx/field-static/gw-token
