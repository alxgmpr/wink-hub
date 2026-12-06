#!/bin/sh
# Run a stock Wink 4.3.60 Lutron binary (from kernel/blobs) with its own glibc.
exec /opt/lutron/lib/ld-linux.so.3 --library-path /opt/lutron/lib /opt/lutron/$(basename "$0" .sh) "$@"
