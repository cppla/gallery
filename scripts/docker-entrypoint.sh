#!/bin/sh
set -eu

fail() {
    printf 'gallery entrypoint: %s\n' "$*" >&2
    exit 1
}

positive_id() {
    case "$2" in ''|*[!0-9]*) fail "$1 must be a positive numeric ID" ;; esac
    [ "${#2}" -le 10 ] && [ "$2" -gt 0 ] && [ "$2" -le 2147483647 ] || fail "$1 is outside the supported ID range"
}

current_uid=$(id -u)
if [ "$current_uid" -ne 0 ]; then
    if [ -n "${GALLERY_RUN_UID:-}" ] && [ "$GALLERY_RUN_UID" != "$current_uid" ]; then
        fail 'changing GALLERY_RUN_UID requires --user 0:0'
    fi
    if [ -n "${GALLERY_RUN_GID:-}" ] && [ "$GALLERY_RUN_GID" != "$(id -g)" ]; then
        fail 'changing GALLERY_RUN_GID requires --user 0:0'
    fi
    exec /usr/local/bin/gallery "$@"
fi

run_uid=${GALLERY_RUN_UID:-10001}
run_gid=${GALLERY_RUN_GID:-10001}
positive_id GALLERY_RUN_UID "$run_uid"
positive_id GALLERY_RUN_GID "$run_gid"
state_dir=${GALLERY_STATE_DIR:-/state}
data_dir=${GALLERY_ROOT:-/data}
case "$state_dir" in /*) ;; *) fail 'GALLERY_STATE_DIR must be an absolute mounted directory' ;; esac
state_lexical=$(realpath -ms -- "$state_dir") || fail 'invalid state directory'
state_real=$(realpath -e -- "$state_dir") || fail 'mount a separate volume at GALLERY_STATE_DIR'
[ "$state_lexical" = "$state_real" ] || fail 'state directory must not contain symbolic links'
[ "$state_real" != / ] || fail 'state directory must not be the filesystem root'
data_real=$(realpath -m -- "$data_dir") || fail 'invalid data directory'
case "$state_real/" in "$data_real/"*) fail 'state must be outside the data directory' ;; esac
case "$data_real/" in "$state_real/"*) fail 'data must be outside the state directory' ;; esac
if [ -d "$data_real" ] && [ "$(stat -Lc '%d:%i' -- "$state_real")" = "$(stat -Lc '%d:%i' -- "$data_real")" ]; then
    fail 'data and state must not mount the same directory'
fi
mountpoint -q -- "$state_real" || fail 'state initialization requires a separate mounted volume'
[ -d "$state_real" ] || fail 'state must be a directory'

# Only the mount directory is initialized. Existing files and all user data retain ownership.
chown -- "$run_uid:$run_gid" "$state_real" || fail 'cannot initialize state ownership (CHOWN capability required)'
exec setpriv --reuid "$run_uid" --regid "$run_gid" --clear-groups \
    --inh-caps=-all --ambient-caps=-all --bounding-set=-all --no-new-privs \
    /bin/sh -c '
        chmod 0700 -- "$1" || exit 1
        shift
        exec /usr/local/bin/gallery "$@"
    ' gallery-state-init "$state_real" "$@"
