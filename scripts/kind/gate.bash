# Sourced by every entry point before touching Docker or a cluster.
readonly cluster=mini-ai-gate
readonly context=kind-$cluster
if ! current=$(kubectl config current-context) || [[ $current != "$context" ]]; then
    echo "Refusing to run: expected kubectl context $context" >&2
    exit 1
fi
export KIND_EXPERIMENTAL_PROVIDER=docker

gate_kubectl() {
    kubectl --context "$context" --namespace "$cluster" --request-timeout=10s "$@"
}

# A matching context name can still be an alias for another cluster.
# Read the endpoint and credentials from this kind control plane only.
use_gate_credentials() {
    gate_tmp=$(mktemp -d)
    trap 'rm -rf "$gate_tmp"' EXIT
    export KUBECONFIG="$gate_tmp/kubeconfig"
    kind get kubeconfig --name "$cluster" >"$KUBECONFIG"
}
