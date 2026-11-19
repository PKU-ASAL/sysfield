FROM python:3.12-slim

WORKDIR /app
COPY scripts /app/scripts

RUN useradd --system --create-home --uid 10001 blueeval \
    && mkdir -p /data/blue /data/exports \
    && chown -R blueeval:blueeval /app /data

USER blueeval
ENV PYTHONPATH=/app PYTHONUNBUFFERED=1

ENTRYPOINT ["python"]
