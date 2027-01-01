#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat >&2 <<'EOF'
usage: conformance/live-provider.sh resolve|test

resolve reads the existing STOW_LIVE_* configuration, selects one provider
profile, and writes active/configured/provider/reason values to GITHUB_OUTPUT.
With no configuration it is an explicit skip unless
STOW_CONFORMANCE_REQUIRE_CONFIGURED=1.

test validates selection, configuration and explicit disposable consent, then
runs the bounded native provider qualification driver. A successful run emits
the observed executed scope to GITHUB_OUTPUT after cleanup is verified.
EOF
}

LIVE_SCOPE="mirror-write-readback-conflict-retry-cleanup"

fail() {
  printf 'live-provider: %s\n' "$*" >&2
  exit 1
}

parse_bool() {
  local name=$1
  local default=$2
  local value=${!name:-}
  # bash 3.2, the system bash on macOS, has no ${value,,}. A developer runs this
  # script through the conformance tests, so the lowercase has to work there and
  # not only on the bash 4+ CI image.
  value=$(printf '%s' "$value" | tr '[:upper:]' '[:lower:]')
  value=${value//$'\n'/}
  value=${value//$'\r'/}
  value=${value#"${value%%[![:space:]]*}"}
  value=${value%"${value##*[![:space:]]}"}
  case "$value" in
    "") printf '%s' "$default" ;;
    1|true|yes|on) printf 'true' ;;
    0|false|no|off) printf 'false' ;;
    *) fail "$name must be a boolean" ;;
  esac
}

emit() {
  local key=$1
  local value=$2
  local line="$key=$value"
  printf '%s\n' "$line"
  if [[ -n ${GITHUB_OUTPUT:-} ]]; then
    printf '%s\n' "$line" >>"$GITHUB_OUTPUT"
  fi
}

# Only active/provider/reason are consumed by the workflow, so a profile is
# reported either as skipped or as the single profile that will run.
skip_profile() {
  emit active false
  emit provider none
  emit reason "$1"
}

run_profile() {
  emit active true
  emit provider "$1"
  emit reason "$2"
}

classify_endpoint() {
  local endpoint=$1
  local authority host
  if [[ $endpoint != https://* ]]; then
    fail "STOW_ENDPOINT must use https for live conformance"
  fi
  authority=${endpoint#https://}
  authority=${authority%%/*}
  authority=${authority%%\?*}
  if [[ -z $authority || $authority == *[[:space:]]* ]]; then
    fail "STOW_ENDPOINT is not a valid HTTPS endpoint"
  fi
  host=$(printf '%s' "$authority" | tr '[:upper:]' '[:lower:]')
  if [[ $host == *.amazonaws.com || $host == *.amazonaws.com.cn ]]; then
    printf 'aws-s3'
  elif [[ $host == *.r2.cloudflarestorage.com ]]; then
    printf 'cloudflare-r2'
  else
    printf 'custom'
  fi
}

# profile_provider is the endpoint class a profile reports during a dry run,
# before a real endpoint is known.
profile_provider() {
  case "$1" in
    cloudflare-r2-custom) printf 'cloudflare-r2' ;;
    *) printf '%s' "$1" ;;
  esac
}

profile_accepts() {
  case "$1" in
    cloudflare-r2-custom) [[ $2 != aws-s3 ]] ;;
    *) [[ $1 == "$2" ]] ;;
  esac
}

resolve() {
  local profile=${STOW_LIVE_PROFILE:-}
  local requested=${STOW_CONFORMANCE_REQUESTED_PROVIDER:-auto}
  local dry_run require_configured actual native
  local missing=()

  case "$profile" in
    aws-s3|cloudflare-r2|custom|cloudflare-r2-custom) ;;
    *) fail "STOW_LIVE_PROFILE must be aws-s3, cloudflare-r2, or custom" ;;
  esac
  case "$requested" in
    auto|aws-s3|cloudflare-r2|custom|cloudflare-r2-custom) ;;
    *) fail "requested provider must be auto, aws-s3, cloudflare-r2, or custom" ;;
  esac
  dry_run=$(parse_bool STOW_CONFORMANCE_DRY_RUN false)
  require_configured=$(parse_bool STOW_CONFORMANCE_REQUIRE_CONFIGURED false)
  native=$(parse_bool STOW_CONFORMANCE_NATIVE_READBACK false)
  if [[ $native == true && ( $requested == auto || $requested == cloudflare-r2-custom ) ]]; then
    fail "native readback requires one explicitly selected provider"
  fi

  if [[ $requested != auto && $requested != "$profile" ]]; then
    skip_profile profile-not-selected
    return 0
  fi
  if [[ $dry_run == true ]]; then
    run_profile "$(profile_provider "$profile")" dry-run
    return 0
  fi

  for name in STOW_ENDPOINT STOW_ACCESS_KEY_ID STOW_SECRET_ACCESS_KEY STOW_LIVE_BUCKET STOW_LIVE_BUCKET_PREFIX; do
    if [[ -z ${!name:-} ]]; then
      missing+=("$name")
    fi
  done
  if ((${#missing[@]} > 0)); then
    local missing_csv
    missing_csv=$(IFS=,; printf '%s' "${missing[*]}")
    skip_profile missing-configuration
    if [[ $require_configured == true ]]; then
      fail "live provider configuration is required (missing: $missing_csv)"
    fi
    return 0
  fi

  actual=$(classify_endpoint "$STOW_ENDPOINT")
  if ! profile_accepts "$profile" "$actual"; then
    skip_profile endpoint-does-not-match-profile
    if [[ $requested != auto || $require_configured == true ]]; then
      fail "the configured endpoint is $actual, which does not match the $profile profile"
    fi
    return 0
  fi

  run_profile "$actual" configured
}

run_test() {
  local dry native
  dry=$(parse_bool STOW_CONFORMANCE_DRY_RUN false)
  native=$(parse_bool STOW_CONFORMANCE_NATIVE_READBACK false)
  export STOW_CONFORMANCE_DRY_RUN=$dry STOW_CONFORMANCE_NATIVE_READBACK=$native
  export STOW_CONFORMANCE_UPSTREAM=1
  if [[ $dry == true ]]; then
    printf 'Dry run only; no provider access or evidence.\n'
    return
  fi
  # resolve classifies the provider in a different process and reports it through
  # $GITHUB_OUTPUT, which does not exist outside CI — so the documented local
  # invocation could never satisfy the requirement it printed. Derive it here, and
  # refuse rather than guess. An explicit value is trusted: CI supplies one, and a
  # caller who names the provider knows something the endpoint does not.
  if [[ -z ${STOW_CONFORMANCE_PROVIDER:-} ]]; then
    local profile actual
    profile=${STOW_LIVE_PROFILE:-}
    [[ -n $profile ]] || fail "STOW_CONFORMANCE_PROVIDER is unset and STOW_LIVE_PROFILE is too, so the provider cannot be identified"
    [[ -n ${STOW_ENDPOINT:-} ]] || fail "STOW_CONFORMANCE_PROVIDER is unset and STOW_ENDPOINT is too, so the provider cannot be identified"
    actual=$(classify_endpoint "$STOW_ENDPOINT")
    if ! profile_accepts "$profile" "$actual"; then
      fail "STOW_CONFORMANCE_PROVIDER is unset and the configured endpoint is $actual, which does not match the $profile profile"
    fi
    STOW_CONFORMANCE_PROVIDER=$actual
    export STOW_CONFORMANCE_PROVIDER
  fi
  [[ $(parse_bool STOW_CONFORMANCE_DISPOSABLE false) == true ]] ||
    fail "STOW_CONFORMANCE_DISPOSABLE=1 is required for live conformance"
  if [[ $native == true ]]; then
    [[ $(classify_endpoint "${STOW_ENDPOINT:-}") == "$STOW_CONFORMANCE_PROVIDER" ]] ||
      fail "native readback requires the matching endpoint profile"
  fi
  local missing=() name
  for name in STOW_ENDPOINT STOW_ACCESS_KEY_ID STOW_SECRET_ACCESS_KEY STOW_LIVE_BUCKET STOW_LIVE_BUCKET_PREFIX; do
    if [[ -z ${!name:-} ]]; then
      missing+=("$name")
    fi
  done
  if ((${#missing[@]} > 0)); then
    local missing_csv
    missing_csv=$(IFS=,; printf '%s' "${missing[*]}")
    fail "live provider configuration is required (missing: $missing_csv)"
  fi
  local python=${STOW_CONFORMANCE_PYTHON:-python3}
  if [[ $python == */* ]]; then
    [[ -x $python ]] || fail "live provider qualification interpreter is not executable: $python"
  else
    command -v "$python" >/dev/null 2>&1 || fail "live provider qualification requires $python"
  fi
  local driver
  driver="${BASH_SOURCE[0]%/*}/native/live_provider_driver.py"
  "$python" -EsB "$driver"
  emit executed "$LIVE_SCOPE"
}

main() {
  local command=${1:-}
  case "$command" in
    resolve) resolve ;;
    test) run_test ;;
    -h|--help|help) usage; exit 0 ;;
    *) usage; exit 64 ;;
  esac
}

main "$@"
