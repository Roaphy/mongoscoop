#!/bin/sh
# Copy the read-only /etc/mongoscoop/config.json seed into the writable data
# folder on first start, then run mongoscoop with the writable copy.
set -eu
if [ -f /etc/mongoscoop/config.json ] && [ ! -f /var/lib/mongoscoop/config.json ]; then
    install -m 0600 /etc/mongoscoop/config.json /var/lib/mongoscoop/config.json
fi
exec /usr/local/bin/mongoscoop "$@"
