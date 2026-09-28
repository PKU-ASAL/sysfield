.DEFAULT_GOAL := help

SHELL := /bin/sh
ENV_FILE ?= platform.env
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
	@test -f "$(ENV_FILE)" || { echo "缺少环境配置：$(ENV_FILE)；先 cp platform.env.example platform.env 并填写配置" >&2; exit 2; }
	@for variable in CYBERFIELD_MASTER_KEY CYBERFIELD_AUTH_MODE CYBERFIELD_AUTH_ORIGIN LOCAL_ADMIN_USERNAME LOCAL_ADMIN_PASSWORD SYSBOX_IMAGE SYSBOX_POSTGRES_PASSWORD CYBERFIELD_WG_ENDPOINT CYBERFIELD_WG_PRIVATE_KEY CYBERFIELD_WG_CONTROL_TOKEN; do \
		grep -Eq "^$${variable}=.+$$" "$(ENV_FILE)" || { echo "环境变量 $${variable} 未填写：$(ENV_FILE)" >&2; exit 2; }; \
	done
	@mkdir -p state/data state/sysbox state/cache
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
