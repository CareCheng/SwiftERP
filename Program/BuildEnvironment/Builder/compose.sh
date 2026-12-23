#!/usr/bin/env bash
set -euo pipefail
directory=$(cd -- "$(dirname -- "$0")" && pwd)
root=$(cd -- "$directory/../../.." && pwd)
mkdir -p -- "$root"/Docker/Builder/{npm,go,cargo,cache,home}
export SWIFTERP_UID
export SWIFTERP_GID
SWIFTERP_UID=$(id -u)
SWIFTERP_GID=$(id -g)
if docker info >/dev/null 2>&1; then
    docker_cmd=(docker)
else
    docker_cmd=(sudo --preserve-env=SWIFTERP_UID,SWIFTERP_GID,HTTP_PROXY,HTTPS_PROXY,NO_PROXY docker)
fi
compose=("${docker_cmd[@]}" compose --file "$directory/compose.yaml")
case "${1:-}" in
    create)
        "${compose[@]}" build builder
        "${compose[@]}" create builder
        ;;
    start)
        "${compose[@]}" start builder
        ;;
    stop)
        "${compose[@]}" stop builder
        ;;
    ps)
        "${compose[@]}" ps -a builder
        ;;
    exec)
        shift
        "${compose[@]}" exec -T builder "$@"
        ;;
    *)
        echo "用法：compose.sh {create|start|stop|ps|exec [命令...]}" >&2
        exit 64
        ;;
esac
