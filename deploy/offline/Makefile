.DEFAULT_GOAL := help

SHELL := /bin/sh
ENV_FILE ?= .env
PROJECT ?= cyberfield
API_URL ?= http://127.0.0.1:39880
WEB_URL ?= http://127.0.0.1:39888
COOKIE_FILE ?=
SERVICE ?=

.PHONY: help verify load-platform load-scenarios load install up down restart status health logs publish scenario-list purge

help:
	@printf '%s\n' \
	  'CyberField offline runtime' \
	  '  make install ENV_FILE=/path/platform.env' \
	  '  make up|down|restart|status|health|logs' \
	  '  make publish API_URL=https://field.example.org' \
	  '  make load-platform|load-scenarios|load' \
	  '  make purge  # destructive: removes this Compose project volumes'

verify:
	@ENV_FILE="$(ENV_FILE)" PROJECT="$(PROJECT)" tools/verify.sh

load-platform:
	@tools/load.sh platform

load-scenarios:
	@tools/load.sh scenarios

load: load-platform load-scenarios

install: verify load up publish

up: verify load-platform
	@ENV_FILE="$(ENV_FILE)" PROJECT="$(PROJECT)" docker compose --project-name "$(PROJECT)" --env-file "$(ENV_FILE)" -f compose.yaml up -d --no-build --pull never --wait --wait-timeout 180

down:
	@ENV_FILE="$(ENV_FILE)" PROJECT="$(PROJECT)" docker compose --project-name "$(PROJECT)" --env-file "$(ENV_FILE)" -f compose.yaml down --remove-orphans

restart:
	@ENV_FILE="$(ENV_FILE)" PROJECT="$(PROJECT)" docker compose --project-name "$(PROJECT)" --env-file "$(ENV_FILE)" -f compose.yaml restart $(SERVICE)

status:
	@ENV_FILE="$(ENV_FILE)" PROJECT="$(PROJECT)" docker compose --project-name "$(PROJECT)" --env-file "$(ENV_FILE)" -f compose.yaml ps -a $(SERVICE)

health:
	@WEB_URL="$(WEB_URL)" tools/health.sh

logs:
	@ENV_FILE="$(ENV_FILE)" PROJECT="$(PROJECT)" docker compose --project-name "$(PROJECT)" --env-file "$(ENV_FILE)" -f compose.yaml logs --tail $${TAIL:-100} $(SERVICE)

publish:
	@API_URL="$(API_URL)" COOKIE_FILE="$(COOKIE_FILE)" ENV_FILE="$(ENV_FILE)" tools/publish.sh

scenario-list:
	@find scenarios -mindepth 1 -maxdepth 1 -type d -name 'test-*' -printf '%f\n' | sort

purge:
	@ENV_FILE="$(ENV_FILE)" PROJECT="$(PROJECT)" docker compose --project-name "$(PROJECT)" --env-file "$(ENV_FILE)" -f compose.yaml down --volumes --remove-orphans
