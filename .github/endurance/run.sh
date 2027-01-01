#!/usr/bin/env bash
set -euo pipefail
umask 077
target=$REVISION
[[ "$target" =~ ^[0-9a-f]{40}$ ]]
test "$(id -un)" = verifier
test "$(uname -m)" = x86_64
test "$(git rev-parse HEAD)" = "$target"
test "$(git rev-parse --is-shallow-repository)" = false
test -z "$(git status --porcelain)"
test "$(go version)" = 'go version go1.26.0 linux/amd64'
test "$(go env CGO_ENABLED)" = 1
test "$(node -p 'process.versions.node.split(".")[0]')" = 24
node -e 'const os=require("node:os"); if(os.availableParallelism()<4 || os.totalmem()<8192*1024*1024) process.exit(1)'
mkdir -p "$HOME" "$TMPDIR" "$XDG_CACHE_HOME" /r/out /r/reports
test "$(stat -c %a /r)" = 700
case "$(findmnt -n -o FSTYPE -T /r)" in ext4|xfs) ;; *) echo 'Unsupported runner disk'; exit 1 ;; esac

processors=${PROCESSORS:-false}
prior=7e8edfa9a77e5dcb77dfef6a00cf6b2105a0f5f9912cae63f9197148c799200b
if [[ "$1" == prepare ]]; then
    python3 -m pip install --user --disable-pip-version-check -r prototypes/f0/requirements.txt
    go mod download
    go mod verify
    if [[ "$processors" == true ]]; then
        mkdir /r/prior
        git archive 71cac1ecdb11ae846a94fd0aa662e20a4c44b551 | tar -xC /r/prior
        (cd /r/prior && go build -tags fons_wasm -trimpath -buildvcs=false -ldflags='-s -w' -o /r/previous ./cmd/fons)
        echo "$prior  /r/previous" | sha256sum -c -
        exit 0
    fi
    for folder in web examples/web/editor examples/web/inspector; do
        npm ci --prefix "$folder" --ignore-scripts --no-audit --no-fund
    done
    # Verify the original Debian cgo outputs up front, before spending hours.
    go build -trimpath -buildvcs=false -ldflags='-s -w' -o /r/default ./cmd/fons
    echo 'dc90f4729e632f45e421aeaa328da3bb80480eb7797e3cec66daa2456014000f  /r/default' | sha256sum -c -
    mkdir /r/previous
    git archive 9b9991a15b9d3ab7bd6f6b3341ca66763078694f | tar -xC /r/previous
    (cd /r/previous && go build -trimpath -buildvcs=false -ldflags='-s -w' -tags fons_web,fons_data -o /r/old ./cmd/fons-workspace)
    echo '5d9a9fcafd345e37b473dfed475bb23b4ec8cb28dd836185a695923c807af354  /r/old' | sha256sum -c -
    exit 0
fi

test "$1" = test
export GOPROXY=off npm_config_offline=true npm_config_audit=false npm_config_fund=false
if [[ "$processors" == true ]]; then
    test -z "${PHASE_DEVICE:-}"
    observe=()
    mode=--processors
    if [[ -n "${WAVE_DEVICE:-}" ]]; then
        [[ "$WAVE_DEVICE" =~ ^[[:alnum:]_-]{1,64}$ ]]
        test -r "/sys/block/$WAVE_DEVICE/stat"
        observe=(--wave-device "$WAVE_DEVICE")
        mode=--processor-waves
    fi
    export FONS_F1_DATA_DIR="$TMPDIR"
    finish_processors() {
        local result=$?
        python3 -B scripts/ci_f1_storage.py /r/t >/r/out/after.json || result=1
        python3 -B /check/reports.py "$result" || result=1
        if [[ "$result" == 0 ]]; then
            python3 -B tests/f43/endurance.py "$mode" --reports /r/reports --revision "$target" \
              --run "$RUN_ID" --attempt "$ATTEMPT" || result=1
        fi
        exit "$result"
    }
    trap finish_processors EXIT
    echo "$prior  /r/previous" | sha256sum -c -
    python3 -B scripts/ci_f1_storage.py /r/t >/r/out/before.json
    npm run verify:f1 -- --out /r/out/f1
    npm run verify:f2a -- --budget-runs 3 --out /r/out/f2a --previous /r/previous --previous-pin "sha256:$prior"
    npm run verify:f3:processors -- --f2a /r/out/f2a --out /r/out/processors.json "${observe[@]}"
    npm run verify:f3:processors -- --extended --f2a /r/out/f2a --out /r/out/processors-extended.json "${observe[@]}"
    exit 0
fi
test -z "${WAVE_DEVICE:-}"
test -f /r/default
test -f /r/old
export PGHOST=/r/s PGPORT=5432 PGDATABASE=postgres PGUSER=verifier
export FONS_TEST_PG='postgres:///postgres?host=/r/s&sslmode=disable'
review=()
if [[ -n "${PHASE_DEVICE:-}" ]]; then
    [[ "$PHASE_DEVICE" =~ ^[[:alnum:]_-]{1,64}$ ]]
    test -r "/sys/block/$PHASE_DEVICE/stat"
    review+=(--timings)
fi
mkdir "$PGHOST"
initdb -D /r/pg -U verifier --locale=C --encoding=UTF8 --auth-local=trust --auth-host=reject >/r/init.log
start_postgres() {
    pg_ctl -D /r/pg -l /r/postgres.log -o "-h '' -k /r/s -p 5432 -c track_wal_io_timing=on" -w start
}
start_postgres
finish() {
    local result=$?
    pg_ctl -D /r/pg -m fast -w stop || result=1
    python3 -B scripts/ci_f1_storage.py /r/t >/r/out/after.json || result=1
    if [[ "$result" == 0 && -z "${PHASE_DEVICE:-}" ]]; then
        python3 -B scripts/ci_volume.py --directory /r/t --profile pressure --out /r/out/volume.json || result=1
    fi
    python3 -B /check/reports.py "$result" || result=1
    if [[ "$result" == 0 ]]; then
        python3 -B tests/f43/endurance.py --reports /r/reports --revision "$target" \
          --run "$RUN_ID" --attempt "$ATTEMPT" "${review[@]}" || result=1
    fi
    # Keep timing overlays outside the native, paired and disk measurements.
    if [[ "$result" == 0 && "${EVENT_TURNS:-false}" == true ]]; then
        start_postgres
        python3 -B tests/f43/turns.py --f2 /r/out/f2 || result=1
        pg_ctl -D /r/pg -m fast -w stop || result=1
    fi
    exit "$result"
}
trap finish EXIT
test "$(psql -XAtc 'SHOW listen_addresses')" = ""
psql -XAtc "select json_object_agg(name,setting) from pg_settings where name in ('server_version_num','fsync','synchronous_commit','full_page_writes','wal_sync_method','server_encoding','track_wal_io_timing')" >/r/out/postgres.json
test "$(psql -XAtc "select current_setting('server_version_num'),current_setting('fsync'),current_setting('synchronous_commit'),current_setting('full_page_writes'),current_setting('wal_sync_method'),current_setting('track_wal_io_timing')")" = '170012|on|on|on|fdatasync|on'
redis-server --version | grep -F 'v=8.0.2 '
"$FONS_F2_BROWSER" --version | grep -F '154.0.8037.57'
python3 -B scripts/ci_f1_storage.py /r/t >/r/out/before.json
stage() {
    local label=$1
    shift
    echo "Starting $label"
    "$@" 2>&1 | tee "/r/$label.log" | awk '/^Running [a-z0-9_-]+$|^[1-8] (postgres|sqlite) (previous|candidate)$/ {print; fflush()}'
}
if [[ -n "${PHASE_DEVICE:-}" ]]; then
    for folder in web examples/web/editor examples/web/inspector; do
        npm run build --prefix "$folder"
    done
    stage clock python3 -B tests/f3/compare_workspace.py --mainline "$PHASE_DEVICE" --out /r/out/clock.json
    stage reverse python3 -B tests/f3/compare_workspace.py --mainline "$PHASE_DEVICE" --invert --out /r/out/inverted.json
    exit 0
fi
stage f2 npm run verify:f2 -- --out /r/out/f2
stage f3 npm run verify:f3 -- --f2 /r/out/f2 --out /r/out/f3
stage extended npm run verify:f3 -- --extended --f2 /r/out/f2 --out /r/out/f3-extended
stage paired python3 -B tests/f3/compare_data.py --baseline mainline --wal --f2 /r/out/f2 --out /r/out/paired.json
if [[ "${REPEAT_INTERRUPTS:-false}" == true ]]; then
    python3 -B /check/reports.py --repeat-interruptions
fi
test -z "$(git status --porcelain)"
