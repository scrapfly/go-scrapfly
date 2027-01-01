#!/usr/bin/env bash
# Runs scripts/upgrade-dependencies.sh against a stub go and a stub curl, with no network.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/bin"

# example.com/lib: the newest release needs a Go newer than the one running and serves a go.mod larger than a pipe buffer.
# example.net/pin: its only newer release needs a newer Go, so it stays where it is and its current release is never read.
# example.org/old: its newest release is older than the version example.com/lib requires, which go get refuses.
cat > "$work/bin/go" <<'STUB'
#!/usr/bin/env bash
case "$1 $2" in
  "env GOVERSION") echo go1.24.0 ;;
  "env GOPROXY") echo "https://httpbin.dev,direct" ;;
  "list -m")
    case "$*" in
      *-versions*example.com/lib) printf 'v1.0.0\nv1.1.0\nv1.2.0\n' ;;
      *-versions*example.net/pin) printf 'v1.0.0\nv1.1.0\n' ;;
      *-versions*example.org/old) printf 'v1.0.0\nv1.1.0\n' ;;
      *) printf 'example.com/lib v1.0.0\nexample.net/pin v1.0.0\nexample.org/old v1.0.0\n' ;;
    esac ;;
  "get "*)
    echo "$*" >> "$STUB_LOG"
    if [ -n "${STUB_FAILURE:-}" ]; then
      echo "go: $STUB_FAILURE" >&2
      exit 1
    fi
    case "$*" in
      *example.org/old@v1.1.0*)
        echo "go: example.com/lib@v1.1.0 indirectly requires example.org/old@v1.1.1-0.20260101000000-000000000000, not example.org/old@v1.1.0" >&2
        exit 1 ;;
    esac ;;
  "mod tidy") ;;
  *) echo "unexpected go call: $*" >&2; exit 1 ;;
esac
STUB
cat > "$work/bin/curl" <<'STUB'
#!/usr/bin/env bash
url=${!#}
case "$url" in
  */example.com/lib/@v/v1.2.0.mod)
    printf 'module example.com/lib\n\ngo 1.99\n\n'
    head -c 1048576 /dev/zero | tr '\0' '#'
    echo ;;
  */example.com/lib/@v/v1.1.0.mod) printf 'module example.com/lib\n\ngo 1.20\n' ;;
  */example.net/pin/@v/v1.1.0.mod) printf 'module example.net/pin\n\ngo 1.99\n' ;;
  */example.org/old/@v/v1.1.0.mod) printf 'module example.org/old\n\ngo 1.20\n' ;;
  *) echo "unexpected curl call: $url" >&2; exit 1 ;;
esac
STUB
chmod +x "$work/bin/go" "$work/bin/curl"

export STUB_LOG="$work/go-get.log"
: > "$STUB_LOG"
PATH="$work/bin:$PATH" bash "$here/upgrade-dependencies.sh"

got=$(cat "$STUB_LOG")
want="get example.com/lib@v1.1.0 example.org/old@v1.1.0
get example.com/lib@v1.1.0"
if [ "$got" != "$want" ]; then
  echo "go get was: $got" >&2
  echo "want: $want" >&2
  exit 1
fi

# Any other failure of go get is one of the script, on the first try.
: > "$STUB_LOG"
if STUB_FAILURE="example.com/lib@v1.1.0: unexpected status" PATH="$work/bin:$PATH" bash "$here/upgrade-dependencies.sh" 2> /dev/null; then
  echo "a failed go get passed" >&2
  exit 1
fi
if [ "$(wc -l < "$STUB_LOG")" -ne 1 ]; then
  echo "go get was tried again: $(cat "$STUB_LOG")" >&2
  exit 1
fi
echo "upgrade-dependencies: ok"
