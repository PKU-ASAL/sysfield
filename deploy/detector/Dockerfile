FROM python:3.12-slim
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
WORKDIR /opt/sysfield
COPY services/detection/src /opt/detection/src
COPY scripts/blue_team /opt/sysfield/scripts/blue_team
ENV PYTHONPATH=/opt/detection/src:/opt/sysfield
RUN chmod -R a+rX /opt/detection /opt/sysfield && mkdir /data && chown 10001:10001 /data
USER 10001:10001
RUN python -c "import detection.__main__; import scripts.blue_team.detection_bscore"
EXPOSE 8080
ENTRYPOINT ["python", "-m", "detection"]
