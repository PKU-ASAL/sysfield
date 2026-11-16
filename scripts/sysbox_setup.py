"""Prepare a new Sysbox signed-host deployment without replacing keys or identities.

`check` is read-only and reports the persisted initialization stage, missing
items, conflict categories and the only safe actions. `prepare` and `enroll`
re-run the same classification under the instance bootstrap lock and publish
files atomically; an old report is never trusted.

Remote worker hosts are declared in SYSBOX_WORKER_AGENT_IDS. `trust-worker`
imports one worker's host public key without ever replacing a stored one, and
`prepare` then updates the API configuration to name it. The API loads these
keys only at startup.

All secret material stays in the selected instance. Identity contents, keys,
database credentials and full private configuration are never printed. Docker
receives configuration and the enrollment token over stdin.
"""
from __future__ import annotations

import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile
from urllib.parse import quote

import yaml
from compose import run
from instance import ROOT, resolve_instance

REPORT_PREFIX = 'SYSBOX_SETUP_REPORT '
FAULT_EXIT = 75

# AGENT_ID and API_URL are interpolated into a POSIX ERE used by grep. The
# caller validates them against these patterns and re.escape() is applied
# before they reach the shell.
AGENT_ID_PATTERN = re.compile(r'[A-Za-z0-9][A-Za-z0-9._-]{0,127}\Z')
API_URL_PATTERN = re.compile(r'https?://[A-Za-z0-9._:\[\]-]+(?:/[A-Za-z0-9._~/-]*)?\Z')


def archive(files: dict[str, tuple[bytes, int, int]]) -> bytes:
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode='w') as tar:
        for name, (data, mode, owner) in files.items():
            item = tarfile.TarInfo(name)
            item.size, item.mode, item.uid, item.gid = len(data), mode, owner, owner
            tar.addfile(item, io.BytesIO(data))
    return output.getvalue()


def worker_agent_ids(value: str, local_agent_id: str) -> tuple[str, ...]:
    """Remote worker hosts whose receipts the API must be able to verify."""
    ids = [item for item in re.split(r'[,\s]+', value or '') if item]
    if len(set(ids)) != len(ids) or local_agent_id in ids:
        raise ValueError('worker agent IDs must be unique and differ from the local agent')
    if any(not AGENT_ID_PATTERN.fullmatch(item) for item in ids):
        raise ValueError('worker agent ID is not a valid identifier')
    return tuple(sorted(ids))


def configurations(env: dict[str, str], agent_id: str, workers: tuple[str, ...] = (),
                   role: str = 'standalone') -> dict[str, bytes]:
    api = yaml.safe_load((ROOT / 'deploy/config/sysbox/sysbox.yaml').read_text())
    # Each host signs with its own key; the API loads exactly these at startup.
    api['api']['execution_grant']['host_public_key_files'] = {
        agent_id: '/etc/sysbox-api/host.pub', **{worker: f'/etc/sysbox-api/hosts/{worker}.pub' for worker in workers}}
    host = yaml.safe_load((ROOT / 'deploy/config/sysbox/host.yaml').read_text())
    # The supervisor deliberately clears inherited environment before providers.
    host['state'] = {'backend': env['host_backend']}
    worker = yaml.safe_load((ROOT / 'deploy/config/sysbox/agent.yaml').read_text())
    configs = {'api/sysbox.yaml': json.dumps(api).encode(),
               'host/sysbox.yaml': json.dumps(host).encode(),
               'worker/agent.yaml': json.dumps(worker).encode()}
    if role == 'worker':
        del configs['api/sysbox.yaml']
    return configs


def prepare_payload(configs: dict[str, bytes], issuer_public_key: bytes | None = None) -> bytes:
    """Files `prepare` may publish. A worker also receives the issuer public key."""
    files = {name: (data, 0o444 if name.startswith('worker/') else 0o600, 0) for name, data in configs.items()}
    if issuer_public_key is not None:
        files['authority/issuer.pub'] = (issuer_public_key, 0o444, 0)
    return archive(files)


def worker_settings(values: dict[str, str]) -> dict:
    """A worker has no local API or database to derive defaults from."""
    agent_id, api_url = values.get('SYSBOX_AGENT_ID') or '', values.get('SYSBOX_AGENT_API') or ''
    backend = values.get('SYSBOX_AGENT_STATE_BACKEND') or ''
    if not AGENT_ID_PATTERN.fullmatch(agent_id) or not API_URL_PATTERN.fullmatch(api_url) or not backend:
        raise ValueError('a worker needs explicit SYSBOX_AGENT_ID, SYSBOX_AGENT_API and SYSBOX_AGENT_STATE_BACKEND')
    if (values.get('SYSBOX_WORKER_AGENT_IDS') or '').strip():
        raise ValueError('workers are declared on the control plane, not on a worker')
    return {'agent_id': agent_id, 'api_url': api_url, 'backend': backend, 'workers': (),
            'substrates': values.get('SYSBOX_AGENT_SUBSTRATES') or 'docker',
            'token': values.get('SYSBOX_API_TOKEN') or '', 'role': 'worker'}


def prior_api_config(report: dict, settings: dict) -> str | None:
    """Digest of the API configuration this instance should hold right now.

    Declaring more workers changes the expected configuration. The published
    one is accepted as the starting point of an update only if it is exactly
    what the same settings produce for the workers it already names; any other
    difference stays a conflict.
    """
    applied, declared = set(report.get('api_workers', [])), set(settings['workers'])
    if 'configuration_drift_api' not in report.get('conflicts', []) or not applied < declared:
        return None
    return digest(configurations({'host_backend': settings['backend']}, settings['agent_id'],
                                 tuple(sorted(applied)))['api/sysbox.yaml'])


def validate_identity(identity: dict, agent_id: str, api_url: str) -> None:
    if identity.get('token') or identity.get('id') != agent_id or identity.get('api_url') != api_url or not identity.get('secret'):
        raise ValueError('identity must match this agent/API and contain only agent communication credentials')


# The step script is the single implementation of both the read-only
# classification and the idempotent publish path, so a check can never describe
# a state the writer would not also reach. It runs inside the selected Sysbox
# image (POSIX sh); tests run the same bytes with a temporary root and a fake
# `sysbox` binary.
STEP_SCRIPT = r'''
set -eu
umask 077

SETUP=${SETUP:-/setup}
AGENT_HOME=${AGENT_HOME:-/var/lib/sysbox-agent}
SYSBOX_HOME=${SYSBOX_HOME:-/var/lib/sysbox}
HOST_HOME=${HOST_HOME:-/var/lib/sysbox-host}
SOCKET_DIR=${SOCKET_DIR:-/run/sysbox-host}
ACTION=${ACTION:-check}
PAYLOAD=${PAYLOAD:-none}
ALLOW_REGISTER=${ALLOW_REGISTER:-0}
IDENTITY_SOURCE=${IDENTITY_SOURCE:-}
SYSBOX_BIN=${SYSBOX_BIN:-sysbox}
AGENT_ID=${AGENT_ID:-}
API_URL=${API_URL:-}
AGENT_ID_RE=${AGENT_ID_RE:-}
API_URL_RE=${API_URL_RE:-}
SUBSTRATES=${SUBSTRATES:-docker}
OWNER_UID=${OWNER_UID:-0}
OWNER_GID=${OWNER_GID:-0}
WORKER_UID=${WORKER_UID:-32000}
WORKER_GID=${WORKER_GID:-32000}
EXPECTED_API_CONFIG_SHA256=${EXPECTED_API_CONFIG_SHA256:-}
EXPECTED_HOST_CONFIG_SHA256=${EXPECTED_HOST_CONFIG_SHA256:-}
EXPECTED_AGENT_CONFIG_SHA256=${EXPECTED_AGENT_CONFIG_SHA256:-}
FAULT_AFTER=${SYSBOX_SETUP_FAULT_AFTER:-0}
# Remote worker hosts (space-separated agent IDs) whose public keys the API loads.
WORKER_IDS=${WORKER_IDS:-}
PRIOR_API_CONFIG_SHA256=${PRIOR_API_CONFIG_SHA256:-}
WORKER_KEY_ID=${WORKER_KEY_ID:-}

# What this host holds. A worker generates its own host key and imports the
# issuer public key; it never has the issuer private key or an API configuration.
ROLE=${ROLE:-standalone}
if [ "$ROLE" = worker ]; then
  AUTHORITY_FILES='host.key host.pub issuer.pub'
  DERIVED='host/host.key:authority/host.key:600 worker/issuer.pub:authority/issuer.pub:444 worker/host.pub:authority/host.pub:444'
  CONFIGS='host/sysbox.yaml worker/agent.yaml'
else
  AUTHORITY_FILES='issuer.key host.key issuer.pub host.pub'
  DERIVED='api/issuer.key:authority/issuer.key:600 host/host.key:authority/host.key:600 api/host.pub:authority/host.pub:444 worker/issuer.pub:authority/issuer.pub:444 worker/host.pub:authority/host.pub:444'
  CONFIGS='api/sysbox.yaml host/sysbox.yaml worker/agent.yaml'
fi
AUTHORITY_TOTAL=$(set -- $AUTHORITY_FILES; echo $#)

MUTATIONS=0
stage=fresh
missing=
conflicts=
actions=
idempotent=false
blocked=false
prep_missing=0
prep_conflicts=0
authority_count=0
authority_complete=0
derived_missing=0
config_missing=0
marker_exists=0
identity_host=0
identity_worker=0
identity_enrollment=0
identity_inprogress=0
identity_intent=0
identity_complete=0
identity_partial=0
identity_none=0
registration_unknown=0
provenance=
provenance_kind=
any_output=0
api_workers=
api_update_pending=0
worker_keys_missing=0

add_missing() { missing=${missing:+$missing,}$1; }
add_conflict() { conflicts=${conflicts:+$conflicts,}$1; }
add_action() { case ",$actions," in *",$1,"*) ;; *) actions=${actions:+$actions,}$1 ;; esac; }
prep_conflict() { prep_conflicts=$((prep_conflicts+1)); add_conflict "$1"; }
prep_miss() { prep_missing=$((prep_missing+1)); add_missing "$1"; }

report() {
  printf 'SYSBOX_SETUP_REPORT stage=%s missing=%s conflicts=%s actions=%s idempotent=%s blocked=%s api_workers=%s\n' \
    "$stage" "${missing:-none}" "${conflicts:-none}" "${actions:-none}" "$idempotent" "$blocked" "${api_workers:-none}"
}

mutate() {
  MUTATIONS=$((MUTATIONS+1))
  if [ "$FAULT_AFTER" -gt 0 ] && [ "$MUTATIONS" -ge "$FAULT_AFTER" ]; then
    echo "injected interruption at persistent write boundary $MUTATIONS" >&2
    exit 75
  fi
}

sha_of() { if [ -f "$1" ]; then sha256sum "$1" | cut -d' ' -f1; fi; }
perm_of() { stat -c '%a' "$1" 2>/dev/null || true; }
is_link() { [ -L "$1" ]; }
sync_file() { sync "$1" 2>/dev/null || sync; }
sync_dir() { sync "$1" 2>/dev/null || sync; }

# Publish one file through a same-directory temporary file: fsync the file,
# atomic rename, then fsync the directory. Callers have already proven that the
# target is absent or byte-identical.
publish() { # source target mode uid gid
  src=$1; dst=$2; mode=$3; uid=$4; gid=$5
  dir=$(dirname "$dst")
  tmp=$(mktemp "$dir/.setup-tmp.XXXXXX")
  cp "$src" "$tmp"
  chmod "$mode" "$tmp"
  chown "$uid:$gid" "$tmp"
  sync_file "$tmp"
  mv -f "$tmp" "$dst"
  sync_dir "$dir"
  mutate
}

publish_empty() { # target mode uid gid
  dst=$1; mode=$2; uid=$3; gid=$4
  dir=$(dirname "$dst")
  tmp=$(mktemp "$dir/.setup-tmp.XXXXXX")
  : > "$tmp"
  chmod "$mode" "$tmp"
  chown "$uid:$gid" "$tmp"
  sync_file "$tmp"
  mv -f "$tmp" "$dst"
  sync_dir "$dir"
  mutate
}

ensure_dir() { # path mode uid gid label
  if is_link "$1"; then prep_conflict "unsafe_symlink_$5"; return; fi
  if [ -e "$1" ] && [ ! -d "$1" ]; then prep_conflict "not_a_directory_$5"; return; fi
  if [ ! -d "$1" ]; then
    install -d -o "$3" -g "$4" -m "$2" "$1"
    mutate
  elif [ "$(stat -c '%a:%u:%g' "$1")" != "$2:$3:$4" ]; then
    chmod "$2" "$1"
    chown "$3:$4" "$1"
    sync_dir "$(dirname "$1")"
    mutate
  fi
}

identity_valid() { # path
  f=$1
  [ -f "$f" ] || return 1
  is_link "$f" && return 1
  if [ -z "$AGENT_ID_RE" ] || [ -z "$API_URL_RE" ]; then return 1; fi
  grep -Eq '"id"[[:space:]]*:[[:space:]]*"'"$AGENT_ID_RE"'"' "$f" || return 1
  grep -Eq '"api_url"[[:space:]]*:[[:space:]]*"'"$API_URL_RE"'"' "$f" || return 1
  grep -Eq '"secret"[[:space:]]*:[[:space:]]*"[^"]+"' "$f" || return 1
  if grep -Eq '"token"[[:space:]]*:[[:space:]]*"[^"]+"' "$f"; then return 1; fi
  return 0
}

# ---- classification ---------------------------------------------------------

classify() {
  missing=; conflicts=; actions=; blocked=false; idempotent=false
  prep_missing=0; prep_conflicts=0; authority_count=0; authority_complete=0
  derived_missing=0; config_missing=0; any_prepare=0
  identity_complete=0; identity_partial=0; identity_none=0; registration_unknown=0
  provenance=; provenance_kind=
  api_workers=; api_update_pending=0; worker_keys_missing=0

  for name in $AUTHORITY_FILES; do
    path=$SETUP/authority/$name
    if is_link "$path"; then prep_conflict "unsafe_symlink_authority_$name"; continue; fi
    if [ -e "$path" ]; then authority_count=$((authority_count+1)); fi
  done
  if [ "$authority_count" -eq "$AUTHORITY_TOTAL" ]; then authority_complete=1; fi
  if [ "$authority_count" -gt 0 ]; then any_prepare=1; fi
  if [ "$authority_count" -gt 0 ] && [ "$authority_count" -lt "$AUTHORITY_TOTAL" ]; then prep_conflict authority_incomplete; fi
  # Control-plane material on a host being set up as a worker is never removed
  # or reused; the instance was initialized for another role.
  if [ "$ROLE" = worker ] && { [ -e "$SETUP/authority/issuer.key" ] || [ -e "$SETUP/api" ]; }; then
    prep_conflict role_mismatch
  fi
  for directory in "$SETUP/api" "$SETUP/host" "$SETUP/worker" "$SETUP/authority" "$SETUP/enrollment" "$AGENT_HOME"; do
    if is_link "$directory"; then prep_conflict unsafe_symlink_directory; fi
  done

  check_pair() { # target source mode label
    t=$1; s=$2; mode=$3; label=$4
    if is_link "$t"; then prep_conflict "unsafe_symlink_$label"; return; fi
    if [ -e "$t" ]; then
      any_prepare=1
      if [ ! -f "$s" ]; then prep_conflict "unproven_source_$label"; return; fi
      [ "$(sha_of "$t")" = "$(sha_of "$s")" ] || prep_conflict "derived_mismatch_$label"
      [ "$(perm_of "$t")" = "$mode" ] || prep_conflict "permission_mismatch_$label"
    else
      derived_missing=$((derived_missing+1))
      prep_miss "derived_$label"
    fi
  }
  for pair in $DERIVED; do
    target=${pair%%:*}; rest=${pair#*:}
    check_pair "$SETUP/$target" "$SETUP/${rest%%:*}" "${rest##*:}" "$(printf %s "$target" | tr /. __)"
  done

  check_config() { # path mode expected label
    p=$1; mode=$2; expected=$3; label=$4
    if is_link "$p"; then prep_conflict "unsafe_symlink_$label"; return; fi
    if [ ! -e "$p" ]; then
      config_missing=$((config_missing+1)); prep_miss "config_$label"; return
    fi
    any_prepare=1
    [ "$(perm_of "$p")" = "$mode" ] || prep_conflict "permission_mismatch_$label"
    if [ -z "$expected" ]; then prep_conflict "unverifiable_config_$label"; return; fi
    [ "$(sha_of "$p")" = "$expected" ] || prep_conflict "configuration_drift_$label"
  }
  api_config=$SETUP/api/sysbox.yaml
  if [ "$ROLE" = worker ]; then
    :
  elif [ -f "$api_config" ] && ! is_link "$api_config" && [ -n "$PRIOR_API_CONFIG_SHA256" ] \
     && [ "$PRIOR_API_CONFIG_SHA256" != "$EXPECTED_API_CONFIG_SHA256" ] \
     && [ "$(sha_of "$api_config")" = "$PRIOR_API_CONFIG_SHA256" ]; then
    # Byte-identical to what these settings produce for the workers it already
    # names: the starting point of an update, not drift.
    any_prepare=1
    [ "$(perm_of "$api_config")" = 600 ] || prep_conflict permission_mismatch_api
    api_update_pending=1; add_missing config_api_workers; add_action prepare
  else
    check_config "$api_config" 600 "$EXPECTED_API_CONFIG_SHA256" api
  fi
  check_config "$SETUP/host/sysbox.yaml" 600 "$EXPECTED_HOST_CONFIG_SHA256" host
  check_config "$SETUP/worker/agent.yaml" 444 "$EXPECTED_AGENT_CONFIG_SHA256" worker

  # Worker keys. A binding the published configuration already names can be
  # neither dropped nor left without its key: the API would trust a host it was
  # not told about, or refuse to start.
  if [ "$ROLE" != worker ] && [ -f "$api_config" ] && ! is_link "$api_config"; then
    for id in $(grep -o '"/etc/sysbox-api/hosts/[A-Za-z0-9._-]*\.pub"' "$api_config" | sed 's#.*/hosts/##; s#\.pub"$##' | sort -u); do
      api_workers=${api_workers:+$api_workers,}$id
      case " $WORKER_IDS " in *" $id "*) ;; *) prep_conflict "trusted_worker_undeclared_$id" ;; esac
    done
  fi
  if is_link "$SETUP/api/hosts"; then prep_conflict unsafe_symlink_worker_keys; fi
  for id in $WORKER_IDS; do
    key=$SETUP/api/hosts/$id.pub
    if is_link "$key"; then prep_conflict "unsafe_symlink_worker_key_$id"; continue; fi
    if [ ! -e "$key" ]; then
      case ",$api_workers," in
        *",$id,"*) prep_conflict "worker_key_missing_$id" ;;
        *) worker_keys_missing=1; add_missing "worker_key_$id" ;;
      esac
      add_action trust_worker
    elif [ "$(wc -c < "$key")" -ne 32 ] || [ "$(perm_of "$key")" != 444 ]; then
      prep_conflict "worker_key_invalid_$id"
    fi
  done

  marker=$SETUP/prepared
  if is_link "$marker"; then prep_conflict unsafe_symlink_prepared; fi
  if [ -f "$marker" ]; then marker_exists=1; any_prepare=1; fi
  if [ "$marker_exists" = 1 ] && { [ "$prep_missing" -gt 0 ] || [ "$prep_conflicts" -gt 0 ]; }; then
    add_conflict marker_inaccurate
  fi
  if [ "$marker_exists" = 0 ] && [ "$prep_missing" -gt 0 ]; then add_action mark_prepared; fi

  host_id=$SETUP/host/identity.json
  worker_id=$AGENT_HOME/identity.json
  enrollment=$SETUP/enrollment/identity.json
  inprogress=$SETUP/enrollment/identity.inprogress
  intent=$SETUP/enrollment/registration-intent
  if [ -e "$host_id" ]; then identity_host=1; fi
  if [ -e "$worker_id" ]; then identity_worker=1; fi
  if [ -e "$enrollment" ]; then identity_enrollment=1; fi
  if [ -e "$inprogress" ]; then identity_inprogress=1; fi
  if [ -e "$intent" ]; then identity_intent=1; fi

  # A valid explicit identity (--identity) is an auditable provenance source.
  if [ -n "$IDENTITY_SOURCE" ]; then
    if identity_valid "$IDENTITY_SOURCE"; then
      provenance=$(sha_of "$IDENTITY_SOURCE"); provenance_kind=explicit
    else
      add_conflict identity_source_invalid
    fi
  fi
  if [ -z "$provenance" ] && [ "$identity_enrollment" = 1 ]; then
    if identity_valid "$enrollment"; then provenance=$(sha_of "$enrollment"); provenance_kind=enrollment
    else add_conflict identity_invalid_enrollment; fi
  fi
  # A complete identity left behind by an interrupted local save is recoverable
  # without registering again; a partial one is not.
  if [ "$identity_enrollment" = 0 ] && [ "$identity_inprogress" = 1 ]; then
    if identity_valid "$inprogress"; then
      provenance=$(sha_of "$inprogress"); provenance_kind=inprogress
      add_action promote_registration
    else
      registration_unknown=1
    fi
  fi
  if [ -n "$provenance" ] && [ "$provenance_kind" = explicit ] && [ "$identity_enrollment" = 1 ] && [ "$(sha_of "$enrollment")" != "$provenance" ]; then
    add_conflict identity_source_conflicts_enrollment
  fi

  if [ "$identity_host" = 1 ] && [ "$identity_worker" = 1 ]; then
    h=$(sha_of "$host_id"); w=$(sha_of "$worker_id")
    if [ "$h" != "$w" ]; then
      add_conflict identity_mismatch
    elif ! identity_valid "$host_id"; then
      add_conflict identity_invalid
    elif [ -n "$provenance" ] && [ "$h" != "$provenance" ]; then
      add_conflict identity_conflicts_provenance
    else
      identity_complete=1
    fi
  elif [ "$identity_host" = 1 ] || [ "$identity_worker" = 1 ]; then
    present=$host_id
    if [ "$identity_host" = 0 ]; then present=$worker_id; fi
    if ! identity_valid "$present"; then
      add_conflict identity_invalid
    elif [ -z "$provenance" ] || [ "$(sha_of "$present")" != "$provenance" ]; then
      add_conflict identity_unproven
      add_action provide_identity
    else
      identity_partial=1; add_missing identity_copy; add_action install_identity_copy
    fi
  else
    identity_none=1
    if [ -n "$provenance" ]; then
      add_missing identity_copies; add_action install_identity
    elif [ "$identity_intent" = 1 ]; then
      registration_unknown=1
      add_action recover_identity
    elif [ "$marker_exists" = 1 ]; then
      add_action enroll
    fi
  fi

  if [ "$registration_unknown" = 1 ]; then
    stage=registration_unknown; blocked=true
  elif [ -n "$conflicts" ]; then
    stage=conflict; blocked=true
  elif [ "$identity_complete" = 1 ]; then
    stage=enrolled; idempotent=true
  elif [ "$identity_partial" = 1 ]; then
    stage=identity_partial
  elif [ "$marker_exists" = 1 ] && [ "$prep_missing" -eq 0 ]; then
    stage=prepared
  elif [ "$authority_count" -gt 0 ] && [ "$authority_complete" = 0 ]; then
    stage=authority_incomplete; blocked=true
  elif [ "$any_prepare" -eq 0 ] && [ "$identity_none" = 1 ]; then
    stage=fresh; add_action prepare
  else
    stage=prepare_incomplete; add_action prepare
  fi
  if [ "$api_update_pending" = 1 ] || [ "$worker_keys_missing" = 1 ]; then idempotent=false; fi
}

verify_prepare() { # marker_required yes|no
  bad=0
  for pair in $DERIVED; do
    t=${pair%%:*}; rest=${pair#*:}; s=${rest%%:*}; mode=${rest##*:}
    [ -f "$SETUP/$t" ] && [ "$(sha_of "$SETUP/$t")" = "$(sha_of "$SETUP/$s")" ] && [ "$(perm_of "$SETUP/$t")" = "$mode" ] || bad=1
  done
  if [ "$ROLE" != worker ]; then
    [ "$(sha_of "$SETUP/api/sysbox.yaml")" = "$EXPECTED_API_CONFIG_SHA256" ] && [ "$(perm_of "$SETUP/api/sysbox.yaml")" = 600 ] || bad=1
  fi
  [ "$(sha_of "$SETUP/host/sysbox.yaml")" = "$EXPECTED_HOST_CONFIG_SHA256" ] && [ "$(perm_of "$SETUP/host/sysbox.yaml")" = 600 ] || bad=1
  [ "$(sha_of "$SETUP/worker/agent.yaml")" = "$EXPECTED_AGENT_CONFIG_SHA256" ] && [ "$(perm_of "$SETUP/worker/agent.yaml")" = 444 ] || bad=1
  [ "$1" = no ] || { [ -f "$SETUP/prepared" ] || bad=1; }
  [ "$bad" = 0 ]
}

# ---- execution --------------------------------------------------------------

# A worker's authority holds a locally generated host key pair and the imported
# issuer public key. It is assembled aside and published by one rename.
create_worker_authority() { # imported issuer public key
  generated=$SETUP/.authority-generated; staging=$SETUP/.authority-staging
  # Neither directory is ever referenced; an interrupted run's leftovers are discarded.
  rm -rf "$generated" "$staging"
  if ! "$SYSBOX_BIN" init --authority-dir "$generated" >/dev/null; then
    rm -rf "$generated"
    add_conflict authority_init_failed; stage=conflict; blocked=true; report; exit 1
  fi
  install -d -o "$OWNER_UID" -g "$OWNER_GID" -m 700 "$staging"
  cp -p "$generated/host.key" "$generated/host.pub" "$staging/"
  cp "$1" "$staging/issuer.pub"
  chmod 644 "$staging/issuer.pub"
  chown "$OWNER_UID:$OWNER_GID" "$staging/host.key" "$staging/host.pub" "$staging/issuer.pub"
  # The issuer key pair generated alongside is never used on a worker.
  rm -rf "$generated"
  sync_dir "$staging"
  mv "$staging" "$SETUP/authority"
  sync_dir "$SETUP"
}

action_prepare() {
  if [ "$blocked" = true ] || [ "$stage" = registration_unknown ]; then report; exit 1; fi
  payload_dir=
  if [ "$PAYLOAD" = config ]; then
    payload_dir=$(mktemp -d)
    trap 'rm -rf "$payload_dir"' EXIT
    if ! tar -xpf - -C "$payload_dir"; then
      add_conflict configuration_payload_missing; stage=conflict; blocked=true; report; exit 1
    fi
  fi
  if [ "$ROLE" = worker ]; then
    imported=${payload_dir:-/nonexistent}/authority/issuer.pub
    if [ -f "$SETUP/authority/issuer.pub" ]; then
      # The issuer this host already trusts is never swapped for another.
      if [ -f "$imported" ] && [ "$(sha_of "$imported")" != "$(sha_of "$SETUP/authority/issuer.pub")" ]; then
        add_conflict issuer_public_key_conflict; stage=conflict; blocked=true; report; exit 1
      fi
    elif [ ! -f "$imported" ] || [ "$(wc -c < "$imported")" -ne 32 ]; then
      add_conflict issuer_public_key_missing; stage=conflict; blocked=true; report; exit 1
    fi
  fi
  if [ "$prep_missing" -eq 0 ] && [ "$prep_conflicts" -eq 0 ] && [ "$marker_exists" = 1 ] && [ "$api_update_pending" = 0 ]; then
    idempotent=true; stage=prepared; report; exit 0
  fi
  if [ "$ROLE" != worker ]; then ensure_dir "$SETUP/api" 700 "$OWNER_UID" "$OWNER_GID" api; fi
  ensure_dir "$SETUP/host" 700 "$OWNER_UID" "$OWNER_GID" host
  ensure_dir "$SETUP/worker" 755 "$OWNER_UID" "$OWNER_GID" worker
  ensure_dir "$HOST_HOME" 700 "$OWNER_UID" "$OWNER_GID" host_home
  ensure_dir "$SYSBOX_HOME" 755 "$OWNER_UID" "$OWNER_GID" sysbox_home
  ensure_dir "$AGENT_HOME" 700 "$WORKER_UID" "$WORKER_GID" agent_home
  ensure_dir "$SOCKET_DIR" 750 "$OWNER_UID" "$WORKER_GID" socket
  if [ "$prep_conflicts" -gt 0 ]; then stage=conflict; blocked=true; report; exit 1; fi

  if [ "$authority_count" -eq 0 ]; then
    if [ "$ROLE" = worker ]; then
      create_worker_authority "$imported"
    elif ! "$SYSBOX_BIN" init --authority-dir "$SETUP/authority" >/dev/null; then
      add_conflict authority_init_failed; stage=conflict; blocked=true; report; exit 1
    fi
    mutate
    authority_count=0
    for name in $AUTHORITY_FILES; do
      if [ -f "$SETUP/authority/$name" ]; then authority_count=$((authority_count+1)); fi
    done
    if [ "$authority_count" -ne "$AUTHORITY_TOTAL" ]; then add_conflict authority_incomplete; stage=conflict; blocked=true; report; exit 1; fi
    authority_complete=1
  elif [ "$authority_complete" -eq 0 ]; then
    add_conflict authority_incomplete; stage=conflict; blocked=true; report; exit 1
  fi

  for pair in $DERIVED; do
    t=${pair%%:*}; rest=${pair#*:}; s=${rest%%:*}; mode=${rest##*:}
    [ -e "$SETUP/$t" ] || publish "$SETUP/$s" "$SETUP/$t" "$mode" "$OWNER_UID" "$OWNER_GID"
  done

  if [ -z "$payload_dir" ]; then
    add_conflict configuration_payload_missing; stage=conflict; blocked=true; report; exit 1
  fi
  for name in $CONFIGS; do
    # A configuration naming an absent key would stop the API. Everything else,
    # including the issuer public key a worker needs first, is still published.
    if [ "$name" = api/sysbox.yaml ] && [ "$worker_keys_missing" = 1 ]; then continue; fi
    if [ ! -e "$SETUP/$name" ] || { [ "$name" = api/sysbox.yaml ] && [ "$api_update_pending" = 1 ]; }; then
      if [ ! -f "$payload_dir/$name" ]; then
        add_conflict configuration_payload_missing; stage=conflict; blocked=true; report; exit 1
      fi
      if [ "$name" = worker/agent.yaml ]; then mode=444; else mode=600; fi
      publish "$payload_dir/$name" "$SETUP/$name" "$mode" "$OWNER_UID" "$OWNER_GID"
    fi
  done
  rm -rf "$payload_dir"

  if [ "$worker_keys_missing" = 1 ]; then classify; report; exit 1; fi

  if ! verify_prepare no; then
    add_conflict verification_failed; stage=conflict; blocked=true; report; exit 1
  fi
  [ -f "$SETUP/prepared" ] || publish_empty "$SETUP/prepared" 600 "$OWNER_UID" "$OWNER_GID"
  if ! verify_prepare yes; then
    add_conflict verification_failed; stage=conflict; blocked=true; report; exit 1
  fi
  if [ "$api_update_pending" = 1 ]; then
    # Report what the instance is now, not what it was before the update.
    classify; report
    if [ "$blocked" = true ]; then exit 1; fi
    exit 0
  fi
  stage=prepared; idempotent=true; report; exit 0
}

# Import one declared worker's host public key. A stored key is never replaced:
# rotating a host key is a separate, deliberate operation.
action_trust_worker() {
  refuse() { add_conflict "$1"; stage=conflict; blocked=true; report; exit 1; }
  [ "$ROLE" != worker ] || refuse role_mismatch
  case " $WORKER_IDS " in *" $WORKER_KEY_ID "*) ;; *) refuse worker_not_declared ;; esac
  [ -n "$WORKER_KEY_ID" ] || refuse worker_not_declared
  hosts=$SETUP/api/hosts
  target=$hosts/$WORKER_KEY_ID.pub
  if is_link "$SETUP/api" || is_link "$hosts" || is_link "$target"; then refuse unsafe_symlink_worker_keys; fi
  incoming=$(mktemp)
  head -c 33 > "$incoming"
  if [ "$(wc -c < "$incoming")" -ne 32 ]; then rm -f "$incoming"; refuse worker_key_invalid; fi
  if [ -e "$target" ]; then
    same=0
    if [ "$(sha_of "$incoming")" = "$(sha_of "$target")" ]; then same=1; fi
    rm -f "$incoming"
    if [ "$same" = 0 ]; then refuse worker_key_conflict; fi
    report; exit 0
  fi
  ensure_dir "$SETUP/api" 700 "$OWNER_UID" "$OWNER_GID" api
  ensure_dir "$hosts" 700 "$OWNER_UID" "$OWNER_GID" worker_keys
  publish "$incoming" "$target" 444 "$OWNER_UID" "$OWNER_GID"
  rm -f "$incoming"
  classify; report; exit 0
}

install_identity_copy() { # source
  src=$1
  if [ "$identity_host" = 0 ]; then
    ensure_dir "$SETUP/host" 700 "$OWNER_UID" "$OWNER_GID" host
    publish "$src" "$SETUP/host/identity.json" 600 "$OWNER_UID" "$OWNER_GID"
  fi
  if [ "$identity_worker" = 0 ]; then
    ensure_dir "$AGENT_HOME" 700 "$WORKER_UID" "$WORKER_GID" agent_home
    publish "$src" "$AGENT_HOME/identity.json" 600 "$WORKER_UID" "$WORKER_GID"
  fi
}

action_enroll() {
  if [ "$stage" = enrolled ]; then idempotent=true; report; exit 0; fi
  if [ "$blocked" = true ] || [ "$stage" = registration_unknown ]; then report; exit 1; fi
  [ -f "$SETUP/prepared" ] || { add_conflict preparation_incomplete; stage=conflict; blocked=true; report; exit 1; }

  if [ "$provenance_kind" = inprogress ]; then
    mv -f "$SETUP/enrollment/identity.inprogress" "$SETUP/enrollment/identity.json"
    sync_dir "$SETUP/enrollment"
    mutate
    if [ -f "$SETUP/enrollment/registration-intent" ]; then
      rm -f "$SETUP/enrollment/registration-intent"; sync_dir "$SETUP/enrollment"; mutate
    fi
    install_identity_copy "$SETUP/enrollment/identity.json"
    verify_identity_complete || { add_conflict verification_failed; stage=conflict; blocked=true; report; exit 1; }
    stage=enrolled; idempotent=true; report; exit 0
  fi
  if [ -n "$provenance" ]; then
    src=$IDENTITY_SOURCE
    if [ "$provenance_kind" = enrollment ]; then src=$SETUP/enrollment/identity.json; fi
    ensure_dir "$SETUP/enrollment" 700 "$OWNER_UID" "$OWNER_GID" enrollment
    if [ "$identity_enrollment" = 0 ]; then
      publish "$src" "$SETUP/enrollment/identity.json" 600 "$OWNER_UID" "$OWNER_GID"
    fi
    install_identity_copy "$SETUP/enrollment/identity.json"
    verify_identity_complete || { add_conflict verification_failed; stage=conflict; blocked=true; report; exit 1; }
    stage=enrolled; idempotent=true; report; exit 0
  fi
  if [ "$identity_intent" = 1 ]; then
    registration_unknown=1; stage=registration_unknown; blocked=true; report; exit 1
  fi
  if [ "$ALLOW_REGISTER" != 1 ]; then
    add_conflict no_identity_source; stage=conflict; blocked=true; report; exit 1
  fi

  ensure_dir "$SETUP/enrollment" 700 "$OWNER_UID" "$OWNER_GID" enrollment
  # Durable intent precedes the cross-system call. If the response is lost this
  # marker prevents a blind re-registration on the next run.
  intent_tmp=$(mktemp "$SETUP/enrollment/.intent.XXXXXX")
  printf 'agent=%s\napi=%s\n' "$AGENT_ID" "$API_URL" > "$intent_tmp"
  chmod 600 "$intent_tmp"; chown "$OWNER_UID:$OWNER_GID" "$intent_tmp"
  sync_file "$intent_tmp"
  mv -f "$intent_tmp" "$SETUP/enrollment/registration-intent"
  sync_dir "$SETUP/enrollment"
  mutate
  if ! IFS= read -r enrollment_token; then
    registration_unknown=1; stage=registration_unknown; blocked=true; report; exit 1
  fi
  if ! "$SYSBOX_BIN" agent register --api "$API_URL" --id "$AGENT_ID" --name "$AGENT_ID" \
    --substrates "$SUBSTRATES" --identity "$SETUP/enrollment/identity.inprogress" --token "$enrollment_token" >/dev/null; then
    registration_unknown=1; stage=registration_unknown; blocked=true; report; exit 1
  fi
  mutate
  if ! identity_valid "$SETUP/enrollment/identity.inprogress"; then
    registration_unknown=1; stage=registration_unknown; blocked=true; report; exit 1
  fi
  chmod 600 "$SETUP/enrollment/identity.inprogress"
  chown "$OWNER_UID:$OWNER_GID" "$SETUP/enrollment/identity.inprogress"
  sync_file "$SETUP/enrollment/identity.inprogress"
  mutate
  mv -f "$SETUP/enrollment/identity.inprogress" "$SETUP/enrollment/identity.json"
  sync_dir "$SETUP/enrollment"
  mutate
  rm -f "$SETUP/enrollment/registration-intent"
  sync_dir "$SETUP/enrollment"
  mutate
  install_identity_copy "$SETUP/enrollment/identity.json"
  verify_identity_complete || { add_conflict verification_failed; stage=conflict; blocked=true; report; exit 1; }
  stage=enrolled; idempotent=true; report; exit 0
}

verify_identity_complete() {
  [ -f "$SETUP/host/identity.json" ] && [ -f "$AGENT_HOME/identity.json" ] || return 1
  [ "$(sha_of "$SETUP/host/identity.json")" = "$(sha_of "$AGENT_HOME/identity.json")" ] || return 1
  identity_valid "$SETUP/host/identity.json"
}

# ---- entry ------------------------------------------------------------------

if [ "$ACTION" = check ] && [ ! -d "$SETUP" ] && [ ! -d "$AGENT_HOME" ]; then
  stage=fresh; add_action prepare; report; exit 0
fi

if [ "$ACTION" != check ]; then
  if [ ! -d "$SETUP" ]; then
    install -d -m 700 "$SETUP"
    mutate
  fi
  exec 9>"$SETUP/.bootstrap.lock"
  flock -x 9
fi

classify
case "$ACTION" in
  check)
    report
    if [ "$blocked" = true ]; then exit 1; fi
    exit 0
    ;;
  prepare) action_prepare ;;
  enroll) action_enroll ;;
  trust-worker) action_trust_worker ;;
  *) echo 'unknown setup action' >&2; exit 2 ;;
esac
'''


def split_list(value: str) -> list[str]:
    return [] if value in ('', 'none') else value.split(',')


def parse_report(output: str) -> dict:
    for line in output.splitlines():
        if not line.startswith(REPORT_PREFIX):
            continue
        fields = {}
        for item in line[len(REPORT_PREFIX):].split():
            key, sep, value = item.partition('=')
            if not sep:
                raise ValueError('malformed setup report')
            fields[key] = value
        if not {'stage', 'missing', 'conflicts', 'actions', 'idempotent', 'blocked'} <= set(fields):
            raise ValueError('incomplete setup report')
        if fields['stage'] not in {'fresh', 'authority_incomplete', 'prepare_incomplete', 'prepared',
                                   'identity_partial', 'enrolled', 'registration_unknown', 'conflict'}:
            raise ValueError('unknown setup stage')
        return {'stage': fields['stage'], 'missing': split_list(fields['missing']),
                'conflicts': split_list(fields['conflicts']), 'actions': split_list(fields['actions']),
                'idempotent': fields['idempotent'] == 'true', 'blocked': fields['blocked'] == 'true',
                'api_workers': split_list(fields.get('api_workers', 'none'))}
    raise ValueError('setup step produced no report')


def digest(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def resolved_settings(ctx, cfg: dict) -> dict:
    # Compose expands dotenv interpolation and process overrides once. Capture
    # privately: this output contains secrets and must never be logged.
    resolved = run(ctx, 'config', '--environment', capture_output=True).stdout
    settings = dict(line.split('=', 1) for line in resolved.splitlines() if '=' in line)
    if ctx.role == 'worker':
        return worker_settings(settings)
    api_service = cfg['services']['sysbox-api']
    agent_id = settings.get('SYSBOX_AGENT_ID') or 'local-docker'
    port = api_service['ports'][0]['published']
    api_url = settings.get('SYSBOX_AGENT_API') or f'http://127.0.0.1:{port}'
    pg = cfg['services']['sysbox-postgres']
    pg_env = pg['environment']
    backend = settings.get('SYSBOX_AGENT_STATE_BACKEND') or (
        f"postgres://{quote(pg_env['POSTGRES_USER'], safe='')}:{quote(pg_env['POSTGRES_PASSWORD'], safe='')}"
        f"@127.0.0.1:{pg['ports'][0]['published']}/{quote(pg_env['POSTGRES_DB'], safe='')}?sslmode=disable&topology={{topology}}")
    if not AGENT_ID_PATTERN.fullmatch(agent_id):
        raise ValueError('SYSBOX_AGENT_ID is not a valid identifier')
    if not API_URL_PATTERN.fullmatch(api_url):
        raise ValueError('SYSBOX_AGENT_API must be an explicit HTTP(S) origin')
    return {'agent_id': agent_id, 'api_url': api_url, 'backend': backend,
            'workers': worker_agent_ids(settings.get('SYSBOX_WORKER_AGENT_IDS') or '', agent_id),
            'substrates': settings.get('SYSBOX_AGENT_SUBSTRATES') or 'docker',
            'token': api_service['environment'].get('SYSBOX_API_TOKEN', '')}


def step_environment(action: str, settings: dict, configs: dict[str, bytes], *, allow_register: bool,
                     payload: str, identity_source: str = '', fault_after: int = 0,
                     worker_key_id: str = '', prior_api_config: str = '') -> dict[str, str]:
    expected = {name: digest(data) for name, data in configs.items()}
    return {
        'ACTION': action,
        'ROLE': settings.get('role', 'standalone'),
        'PAYLOAD': payload,
        'ALLOW_REGISTER': '1' if allow_register else '0',
        'AGENT_ID': settings['agent_id'],
        'API_URL': settings['api_url'],
        'AGENT_ID_RE': re.escape(settings['agent_id']),
        'API_URL_RE': re.escape(settings['api_url']),
        'SUBSTRATES': settings['substrates'],
        'EXPECTED_API_CONFIG_SHA256': expected.get('api/sysbox.yaml', ''),
        'EXPECTED_HOST_CONFIG_SHA256': expected['host/sysbox.yaml'],
        'EXPECTED_AGENT_CONFIG_SHA256': expected['worker/agent.yaml'],
        'IDENTITY_SOURCE': identity_source,
        'SYSBOX_SETUP_FAULT_AFTER': str(fault_after),
        'WORKER_IDS': ' '.join(settings['workers']),
        'WORKER_KEY_ID': worker_key_id,
        'PRIOR_API_CONFIG_SHA256': prior_api_config,
    }


def container_command(ctx, image: str, mounts: dict[str, str], environment: dict[str, str], *,
                      network: str, identity_file: Path | None = None, read_only: bool = False) -> list[str]:
    command = ['docker', 'run', '--rm', '-i', '--pull', 'never', '--network', network, '--entrypoint', '/bin/sh']
    for name, suffix in mounts.items():
        source = ctx.data_root / name
        if source.is_symlink():
            raise ValueError('instance directories must not be symlinks')
        command += ['-v', f'{source}:{suffix}' + (':ro' if read_only else '')]
    if identity_file:
        command += ['-v', f'{identity_file}:/input/identity.json:ro']
    for key, value in environment.items():
        if '\n' in value or '\r' in value:
            raise ValueError('setup parameters must be single-line')
        command += ['-e', f'{key}={value}']
    return command + [image, '-eu', '-c', STEP_SCRIPT]


CHECK_MOUNTS = {'sysbox-security': '/setup', 'sysbox-agent': '/var/lib/sysbox-agent'}


def read_only_mounts(ctx) -> dict[str, str]:
    """Only existing identity/config roots, never created as a side effect."""
    return {name: target for name, target in CHECK_MOUNTS.items()
            if (ctx.data_root / name).exists()}


def run_step(ctx, image: str, action: str, settings: dict, **kwargs) -> dict:
    """Run one step; resume a worker update from the configuration already published.

    A step that sees an API configuration differing from the expected one blocks
    before writing anything. When that configuration is what these settings
    produce for a subset of the declared workers, the step runs again knowing
    its digest, and re-verifies it under the instance lock.
    """
    report = execute_step(ctx, image, action, settings, **kwargs)
    prior = prior_api_config(report, settings)
    if prior is None:
        return report
    return execute_step(ctx, image, action, settings, prior_api_config=prior, **kwargs)


def execute_step(ctx, image: str, action: str, settings: dict, *, payload: bytes = b'', payload_kind: str = 'none',
                 allow_register: bool = False, identity: Path | None = None, network: str = 'none',
                 check_only: bool = False, fault_after: int = 0, worker_key_id: str = '',
                 prior_api_config: str = '') -> dict:
    configs = configurations({'host_backend': settings['backend']}, settings['agent_id'], settings['workers'],
                             settings.get('role', 'standalone'))
    mounts = {'sysbox-security': '/setup', 'sysbox': '/var/lib/sysbox',
              'sysbox-host': '/var/lib/sysbox-host', 'sysbox-agent': '/var/lib/sysbox-agent',
              'sysbox-socket': '/run/sysbox-host'}
    if check_only:
        # Read-only diagnosis needs only the two identity/config roots.
        mounts = read_only_mounts(ctx)
    temporary = None
    result = None
    try:
        if identity:
            fd, name = tempfile.mkstemp(prefix='sysbox-identity-', suffix='.json')
            with os.fdopen(fd, 'wb') as stream:
                stream.write(identity.read_bytes())
            os.chmod(name, 0o600)
            temporary = Path(name)
        environment = step_environment(action, settings, configs, allow_register=allow_register,
                                       payload=payload_kind,
                                       identity_source='/input/identity.json' if temporary else '',
                                       fault_after=fault_after, worker_key_id=worker_key_id,
                                       prior_api_config=prior_api_config)
        command = container_command(ctx, image, mounts, environment, network=network, identity_file=temporary,
                                    read_only=check_only)
        result = subprocess.run(command, input=payload, stdout=subprocess.PIPE,
                                stderr=subprocess.DEVNULL, check=False)
    finally:
        if temporary:
            temporary.unlink(missing_ok=True)
    if result is None:
        raise ValueError('Sysbox setup step did not run')
    report = parse_report(result.stdout.decode('utf-8', 'replace')) if result.stdout else None
    if report is None:
        raise ValueError('Sysbox setup step did not report a state; preserve existing files')
    if result.returncode not in (0, 1, FAULT_EXIT):
        raise ValueError('Sysbox setup step failed; preserve existing files')
    report['exit_code'] = result.returncode
    return report


def read_public_key(path: Path) -> bytes:
    """A raw Ed25519 public key handed over from another host."""
    if path.is_symlink() or not path.is_file():
        raise ValueError('public key must be a regular file')
    key = path.read_bytes()
    if len(key) != 32:
        raise ValueError('public key must be a raw 32-byte Ed25519 key')
    return key


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['check', 'prepare', 'enroll', 'trust-worker'])
    parser.add_argument('--agent-id', help='trust-worker: a worker declared in SYSBOX_WORKER_AGENT_IDS')
    parser.add_argument('--host-public-key', type=Path, help='trust-worker: raw public key generated on that worker')
    parser.add_argument('--issuer-public-key', type=Path,
                        help='prepare on a worker: issuer public key from the control plane')
    parser.add_argument('--env-file', type=Path, default=ROOT / '.env')
    parser.add_argument('--project', help='Compose project override; defaults to the environment file')
    parser.add_argument('--identity', type=Path, help='explicit previously enrolled identity; never rotated')
    args = parser.parse_args()
    try:
        ctx = resolve_instance(project=args.project, env_file=args.env_file, caller_cwd=Path.cwd(), environ=os.environ)
        cfg = json.loads(run(ctx, 'config', '--format', 'json', capture_output=True).stdout)
        worker = ctx.role == 'worker'
        image = cfg['services']['sysbox-host' if worker else 'sysbox-api']['image']
        settings = resolved_settings(ctx, cfg)
        identity = None
        if args.identity:
            if not args.identity.is_file() or args.identity.is_symlink():
                raise ValueError('explicit identity must be a regular private file')
            identity = json.loads(args.identity.read_text())
            validate_identity(identity, settings['agent_id'], settings['api_url'])
        if args.action == 'check':
            report = run_step(ctx, image, 'check', settings, identity=args.identity, check_only=True)
            print(json.dumps(report, indent=2))
            return 1 if report['blocked'] else 0
        if args.action == 'trust-worker':
            if worker or args.identity or not args.agent_id or not args.host_public_key:
                raise ValueError('trust-worker runs on the control plane with --agent-id and --host-public-key')
            if args.agent_id not in settings['workers']:
                raise ValueError('declare the worker in SYSBOX_WORKER_AGENT_IDS first')
            report = run_step(ctx, image, 'trust-worker', settings, payload=read_public_key(args.host_public_key),
                              payload_kind='worker_key', worker_key_id=args.agent_id)
            print(json.dumps(report, indent=2))
            if report['exit_code'] != 0:
                raise SystemExit(1)
            print('Stored the worker host public key; run prepare, then restart sysbox-api to load it.')
            return 0
        if args.agent_id or args.host_public_key:
            raise ValueError('--agent-id and --host-public-key apply to trust-worker only')
        if args.action == 'prepare':
            if args.identity:
                raise ValueError('--identity applies to enroll, not prepare')
            if args.issuer_public_key and not worker:
                raise ValueError('--issuer-public-key applies to a worker; the control plane generates its own')
            issuer = read_public_key(args.issuer_public_key) if args.issuer_public_key else None
            payload = prepare_payload(configurations({'host_backend': settings['backend']}, settings['agent_id'],
                                                     settings['workers'], settings.get('role', 'standalone')), issuer)
            report = run_step(ctx, image, 'prepare', settings, payload=payload, payload_kind='config')
            print(json.dumps(report, indent=2))
            if report['blocked'] or report['exit_code'] != 0:
                raise SystemExit(1)
            if worker:
                print(f'Prepared worker host. Hand {ctx.data_root}/sysbox-security/worker/host.pub to the control '
                      'plane (trust-worker), then enroll.')
            else:
                print('Prepared signed-host configuration; start sysbox-api, then enroll.')
            return 0
        if args.issuer_public_key:
            raise ValueError('--issuer-public-key applies to prepare only')
        source_label = 'explicit identity' if identity else 'host enrollment'
        if identity:
            payload, payload_kind, allow_register, network = b'', 'identity', False, 'none'
        else:
            token = settings['token']
            if '\n' in token or '\r' in token:
                raise ValueError('enrollment API token must be single-line')
            payload, payload_kind, allow_register, network = (token + '\n').encode(), 'none', True, 'host'
        report = run_step(ctx, image, 'enroll', settings, payload=payload, payload_kind=payload_kind,
                          allow_register=allow_register, identity=args.identity, network=network)
        print(json.dumps(report, indent=2))
        if report['blocked'] or report['exit_code'] != 0:
            raise SystemExit(1)
        print(f'Installed enrolled identity from {source_label}; start sysbox-host and sysbox-agent.')
        return 0
    except (ValueError, OSError, subprocess.CalledProcessError):
        # Exception payloads may contain secret environment values or paths.
        raise SystemExit('Sysbox setup failed; preserve existing state and inspect the read-only check report.')


if __name__ == '__main__':
    raise SystemExit(main())
