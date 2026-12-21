# Sourced by every entry point before touching Docker or a cluster.
readonly cluster=mini-ai-gate
readonly context=kind-$cluster
readonly worker="$cluster-worker" worker2="$cluster-worker2"
readonly workers=("$worker" "$worker2")
if ! current=$(kubectl config current-context) || [[ $current != "$context" ]]; then
    echo "Refusing to run: expected kubectl context $context" >&2
    exit 1
fi
export KIND_EXPERIMENTAL_PROVIDER=docker

gate_kubectl() {
    kubectl --context "$context" --namespace "$cluster" --request-timeout=10s "$@"
}

register_gpu() {
    local node=$1 count=$2
    shift 2
    gate_kubectl patch node "$node" --subresource=status --type=merge \
        --patch '{"status":{"capacity":{"nvidia.com/gpu":"'"$count"'"}}}' "$@"
}

start_gate_run() {
    open_gate_report "$@"
    git rev-parse HEAD
}

record_gate_sources() {
    local sources=(cmd/k8s-gate/*.go internal/k8s/*.go internal/jobmanifest/*.go go.mod go.sum
                   scripts/kind/{gate.bash,verify.sh} "$@")
    git status --porcelain -- "${sources[@]}"
    sha256sum "${sources[@]}"
}

# A stale -run pattern can exit successfully without exercising a single test.
run_gate_tests() {
    local package=$1 test_name output status=0
    shift
    local IFS='|'
    # Both packages append to fake.log. Only this invocation can prove a pass.
    output=$(KUBECONFIG=/dev/null go test -count=1 -v -run "^($*)$" "$package") || status=$?
    printf '%s\n' "$output" | tee -a "$run/fake.log"
    (( status == 0 )) || return "$status"
    for test_name in "$@"; do
        if ! grep -q "^--- PASS: $test_name " <<< "$output"; then
            echo "Expected $test_name to pass in $package" >&2
            return 1
        fi
    done
}

# Allocate a fresh evidence directory. Never reuse a report.
open_gate_report() {
    open_kind_report k8s-gate "Usage: $0 RUN_NUMBER" "$@"
}

open_kind_report() {
    local suite=$1 usage=$2
    shift 2
    if [[ $# != 1 || ! $1 =~ ^[0-9]{3,}$ ]]; then
        echo "$usage" >&2
        exit 1
    fi
    cd "$(dirname "${BASH_SOURCE[0]}")/../.."
    run=".local/reports/$suite/$1"
    mkdir -p ".local/reports/$suite"
    mkdir "$run"
    # Keep the pipe open on a group interrupt until the EXIT trap logs cleanup.
    exec > >(trap '' INT TERM; exec tee "$run/run.log") 2>&1
    echo "[$(date -Is)] $0 $1"
}

record_platform_sources() {
    local suite=$1
    shift
    local modules=(scripts/kind/{platform-run.mjs,platform-evidence.mjs})
    local driver=()
    if [[ $suite == dispatch ]]; then
        # Keep the original 08K stdout and run.log digest list intact.
        sha256sum "${modules[@]}" > "$run/platform-modules.sha256"
    else
        driver=("scripts/kind/$suite.mjs" "${modules[@]}")
    fi
    # Both experiments use dispatch.mjs for cleanup.
    sha256sum "$gate_tmp/platform" scripts/kind/{gate.bash,verify.sh} "scripts/kind/test-$suite.sh" \
        "${driver[@]}" scripts/kind/{dispatch.mjs,watch-events.mjs,design-pod.mjs,job-patch.mjs} \
        "scripts/kind/check-$suite.mjs" "$@"
}

check_platform_preflight() {
    local resources
    gate_kubectl get nodes -o json > "$run/nodes.json"
    resources=$(gate_kubectl api-resources --namespaced --verbs=list -o name | paste -sd,)
    gate_kubectl get "$resources" -l mini-ai-platform.io/managed-by=mini-ai-platform -o name > "$run/preflight.txt"
    if [[ -s $run/preflight.txt ]]; then
        echo "Refusing to start with platform-managed objects"
        cat "$run/preflight.txt"
        exit 1
    fi
}

# Bash disables errexit inside an until condition. Probes explicitly exit
# on API errors so only an observed, not-yet-ready state is retried.
wait_for_nodes() {
    local deadline=$((SECONDS + $1)) probe=$2 description=$3
    until "$probe"; do
        if (( SECONDS >= deadline )); then
            echo "Timed out waiting for $description" >&2
            gate_kubectl get nodes >&2
            exit 1
        fi
        sleep 1
    done
}

# A matching context name can still be an alias for another cluster.
# Read the endpoint and credentials from this kind control plane only.
use_gate_credentials() {
    export KUBECONFIG="$1/kubeconfig"
    kind get kubeconfig --name "$cluster" >"$KUBECONFIG"
}
