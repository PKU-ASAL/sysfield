#!/bin/sh
set -e
printf '%s\n' "$TOMCAT_FLAG" > /opt/tomcat-flag
chmod 0400 /opt/tomcat-flag