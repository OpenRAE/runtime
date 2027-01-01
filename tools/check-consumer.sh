#!/usr/bin/env bash
# Use the released source archive from another Go project. Usage: check-consumer.sh SOURCE_ARCHIVE
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir "$work/release" "$work/consumer" "$work/state"
tar -xzf "$1" -C "$work/release"
cd "$work/consumer"
cat > main.go <<'GO'
package main

import (
	"context"

	"github.com/OpenRAE/runtime/implementations/go/runtime/store"
	_ "github.com/OpenRAE/runtime/implementations/go/runtime/temporal"
)

func main() {
	ctx := context.Background()
	ledger, err := store.NewSQLite("/state")
	check(err)
	lease, err := ledger.Acquire(ctx, "target:consumer")
	check(err)
	check(ledger.AdmitRuntime(ctx, "target:consumer", "run:consumer"))
	state, err := ledger.LoadSnapshotState(ctx)
	check(err)
	_, err = ledger.SaveSnapshot(ctx, state.Snapshot, state.Revision)
	check(err)
	check(ledger.Close())
	check(lease.Close())
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
GO
module=github.com/OpenRAE/runtime/implementations/go
go mod init example.org/consumer
go mod edit "-require=$module@v0.0.0" "-replace=$module=$work/release/implementations/go"
go mod tidy
CGO_ENABLED=0 go build -o consumer .
# The program has no network and no host files.
bwrap --unshare-all --die-with-parent --clearenv --cap-drop ALL \
  --ro-bind "$work/consumer/consumer" /consumer --bind "$work/state" /state --tmpfs /tmp --proc /proc --dev /dev /consumer
[[ -n "$(ls "$work/state")" ]]
