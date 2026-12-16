#!/bin/sh
# ci-go-warm.sh compiles, into the shared Go build cache, what the db and
# server test steps and test-race each need (IMM-3473): the db and server test
# binaries and the -race db one. Run once by the warm-go step so those steps
# do not each compile the same packages at the same moment. Nothing is
# executed: `go test -c -o /dev/null` builds and discards the binary, so no
# TestMain runs and no database is needed. Build flags match the steps that read the
# cache (none are added here), or the entries would not be shared.
#
# A compile error fails the step, as it would fail every step behind it.
set -eu

for pkg in ./server ./db; do
  echo "ci-go-warm: $pkg" >&2
  go test -c -o /dev/null "$pkg"
done
echo "ci-go-warm: -race ./db" >&2
go test -race -c -o /dev/null ./db
