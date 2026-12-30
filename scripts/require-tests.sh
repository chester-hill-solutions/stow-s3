# Shared by the two packed-consumer steps. Keep the exact minimum independent
# of the broader selector so removing a released-reader test cannot turn green.
set -eo pipefail
require_tests() {
  local package=$1 extra='' allow=''
  shift
  if [[ $1 == --migration ]]; then
    shift
    extra='|TestBloodReleased.*|TestBloodMigration.*'
    if [[ $TARGET == darwin-* && $(uname -s) == Darwin ]]; then
      allow=TestBloodMigrationRefusesInvalidFilenames
    fi
  fi
  local IFS='|'
  scripts/with-frozen-bridge.sh go test -count=1 -v "$package" -run "^($*$extra)$" | awk -v required="$*" -v allow="$allow" '
    { print }
    /^--- PASS: / { passed[$3] = 1 }
    $1 == "---" && $2 == "SKIP:" {
      # Only the EILSEQ/EINVAL fixture refusal, immediately inside this test.
      if (allow != "" && $3 == allow && /^--- SKIP: / && !waived &&
          start == "=== RUN   " allow &&
          reason ~ /^    blood_migration_records_test\.go:[0-9]+: filesystem rejects non-UTF-8 names$/) {
        print "::notice::macOS filesystem rejects non-UTF-8 names; skipped " allow
        waived = allow
      } else {
        failed = 1
      }
    }
    { start = reason; reason = $0 }
    END {
      count = split(required, names, /[|]/)
      for (i = 1; i <= count; i++) {
        if (!(names[i] in passed) && names[i] != waived) {
          print "Required test did not pass:", names[i]
          failed = 1
        }
      }
      exit failed
    }'
}
