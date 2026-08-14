#!/bin/sh
set -eu
set -f

if [ "$#" -eq 0 ]; then
  echo "usage: $0 DIRECTORY..." >&2
  exit 2
fi

normalize_directory() {
  normalized=$1
  while [ "$normalized" != "/" ] && [ "${normalized%/}" != "$normalized" ]; do
    normalized=${normalized%/}
  done
  if [ -z "$normalized" ] || [ "$normalized" = "/" ]; then
    echo "refusing unsafe directory: $1" >&2
    return 1
  fi
}

check_no_symlink_components() {
  checked=$1
  case "$checked" in
    /*) current=/; remaining=${checked#/} ;;
    *) current=; remaining=$checked ;;
  esac
  old_ifs=$IFS
  IFS=/
  set -- $remaining
  IFS=$old_ifs
  for component do
    [ -n "$component" ] || continue
    case "$component" in
      .|..)
        echo "refusing dot path component: $checked" >&2
        return 1
        ;;
    esac
    if [ "$current" = "/" ]; then
      current=/$component
    elif [ -n "$current" ]; then
      current=$current/$component
    else
      current=$component
    fi
    if [ -L "$current" ]; then
      echo "refusing symbolic-link component: $current" >&2
      return 1
    fi
  done
}

for requested do
  normalize_directory "$requested"
  directory=$normalized
  check_no_symlink_components "$directory"
  if [ -L "$directory" ]; then
    echo "refusing symbolic link: $directory" >&2
    exit 1
  fi
  if [ -e "$directory" ] && [ ! -d "$directory" ]; then
    echo "refusing non-directory: $directory" >&2
    exit 1
  fi
done

for requested do
  normalize_directory "$requested"
  directory=$normalized
  if [ ! -e "$directory" ]; then
    mkdir -p -- "$directory"
  fi
  if ! check_no_symlink_components "$directory" || [ -L "$directory" ] || [ ! -d "$directory" ]; then
    echo "directory changed while initializing: $directory" >&2
    exit 1
  fi
  find -P "$directory" -maxdepth 0 -type d -exec chmod 700 -- {} \;
done
