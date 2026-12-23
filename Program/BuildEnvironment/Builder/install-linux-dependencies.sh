#!/bin/sh
set -eu
set -- ca-certificates curl build-essential pkg-config libwebkit2gtk-4.1-dev \
    libayatana-appindicator3-dev librsvg2-dev patchelf fonts-noto-cjk xauth xdotool xvfb dbus-x11

apt-get -o Acquire::Retries=3 update
apt-get -y --print-uris --no-install-recommends install "$@" > /tmp/swifterp-apt-packages
awk 'NF >= 3 && $1 ~ /^\047https?:/ {gsub(/\047/, "", $1); print $1, $2, $3, (NF == 4 ? $4 : "-")}' /tmp/swifterp-apt-packages |
    xargs -r -P 20 -n 4 sh -c '
        artifact="/var/cache/swifterp/$2"
        if [ ! -s "$artifact" ]; then
            if [ "$4" = "-" ]; then
                /usr/lib/apt/apt-helper -o Acquire::Retries=3 download-file "$1" "$artifact.partial"
            else
                /usr/lib/apt/apt-helper -o Acquire::Retries=3 download-file "$1" "$artifact.partial" "$4"
            fi
            [ "$(stat -c %s "$artifact.partial")" = "$3" ]
            mv -- "$artifact.partial" "$artifact"
        fi
        cp -- "$artifact" /var/cache/apt/archives/
    ' _
apt-get -y --no-download --no-install-recommends install "$@"
rm -rf /var/lib/apt/lists/* /tmp/swifterp-apt-packages
