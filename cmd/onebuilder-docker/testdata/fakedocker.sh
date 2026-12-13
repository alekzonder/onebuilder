#!/bin/sh
# A docker CLI for tests. $FAKE_DOCKER_DIR holds its world:
#   local/<ref>, remote/<ref>   an image: line 1 its digest, line 2 its labels as JSON
#   calls.log                   every command line it was called with
# and knobs, files whose presence changes its behaviour:
#   fail-build, fail-push       the command fails
#   no-buildx                   "docker buildx" is not installed
#   registry-denied           the registry refuses to answer: the login expired
#   registry-down               nothing that needs the registry works
#   stale-latest-once           the next push of a :latest tag is overtaken by another image
D="$FAKE_DOCKER_DIR"
mkdir -p "$D/local" "$D/remote"
echo "$*" >> "$D/calls.log"

enc() { printf '%s' "$1" | tr '/:' '__'; }
down() {
  if [ -e "$D/registry-down" ]; then
    echo "ERROR: failed to do request: Head \"http://registry/v2/\": dial tcp 127.0.0.1:5000: connect: connection refused" >&2
    exit 1
  fi
}
# denied <ref> <style>: the registry refuses to tell, the way real ones word it.
denied() {
  [ -e "$D/registry-denied" ] || return 0
  if [ "$2" = pull ]; then
    echo "Error response from daemon: pull access denied for ${1%:*}, repository does not exist or may require 'docker login': denied: requested access to the resource is denied" >&2
  else
    echo "ERROR: $1: failed to resolve source metadata: pull access denied, repository does not exist or may require authorization: server message: insufficient_scope: authorization failed" >&2
  fi
  exit 1
}

case "$1" in
build)
  shift
  labels="" tag=""
  while [ $# -gt 1 ]; do
    case "$1" in
      --label) k="${2%%=*}"; v=$(printf '%s' "${2#*=}" | sed 's/"/\\"/g'); labels="$labels${labels:+,}\"$k\":\"$v\""; shift ;;
      -t) tag="$2"; shift ;;
      -f|--build-arg|--target|--platform) shift ;;
    esac
    shift
  done
  if [ -e "$D/fail-build" ]; then echo "ERROR: failed to solve: process did not complete successfully" >&2; exit 1; fi
  echo "#1 building $tag" >&2
  digest="sha256:$(printf '%s' "$tag{$labels}" | sha256sum | cut -c1-64)"
  printf '%s\n{%s}\n' "$digest" "$labels" > "$D/local/$(enc "$tag")"
  ;;
push)
  ref="$2"
  down
  if [ -e "$D/fail-push" ] || [ -e "$D/fail-push-$(enc "$ref")" ]; then echo "denied: requested access to the resource is denied" >&2; exit 1; fi
  [ -e "$D/local/$(enc "$ref")" ] || { echo "An image does not exist locally with the tag: $ref" >&2; exit 1; }
  cp "$D/local/$(enc "$ref")" "$D/remote/$(enc "$ref")"
  cp "$D/remote/$(enc "$ref")" "$D/remote/$(enc "${ref%:*}@$(head -n 1 "$D/local/$(enc "$ref")")")"
  case "$ref" in
    *:latest)
      if [ -e "$D/stale-latest-once" ]; then
        rm "$D/stale-latest-once"
        printf 'sha256:0000000000000000\n{}\n' > "$D/remote/$(enc "$ref")"
      fi ;;
  esac
  echo "${ref##*:}: digest: $(head -n 1 "$D/remote/$(enc "$ref")") size: 855"
  ;;
tag)
  [ -e "$D/local/$(enc "$2")" ] || { echo "Error response from daemon: No such image: $2" >&2; exit 1; }
  cp "$D/local/$(enc "$2")" "$D/local/$(enc "$3")"
  ;;
pull)
  ref="$3"
  down
  denied "$ref" pull
  if [ ! -e "$D/remote/$(enc "$ref")" ]; then
    echo "Error response from daemon: failed to resolve reference \"$ref\": $ref: not found" >&2; exit 1
  fi
  cp "$D/remote/$(enc "$ref")" "$D/local/$(enc "$ref")"
  echo "$ref"
  ;;
image)
  case "$2" in
  rm) rm -f "$D/local/$(enc "$3")" ;;
  inspect)
    shift 2
    format=""
    if [ "$1" = "--format" ]; then format="$2"; shift 2; fi
    f="$D/local/$(enc "$1")"
    if [ ! -e "$f" ]; then echo "[]"; echo "Error response from daemon: No such image: $1" >&2; exit 1; fi
    case "$format" in
      *Labels*) sed -n 2p "$f" ;;
      *Id*) head -n 1 "$f" ;;
      *) echo "[{}]" ;;
    esac
    ;;
  esac
  ;;
buildx)
  if [ -e "$D/no-buildx" ]; then echo "docker: 'buildx' is not a docker command." >&2; exit 1; fi
  ref="$4"
  down
  denied "$ref" inspect
  f="$D/remote/$(enc "$ref")"
  if [ ! -e "$f" ]; then echo "ERROR: $ref: not found" >&2; exit 1; fi
  if [ "$5" = "--format" ]; then
    printf '{"architecture":"amd64","config":{"Labels":%s}}\n' "$(sed -n 2p "$f")"
  else
    echo "Name: $ref"
    echo "Digest: $(head -n 1 "$f")"
  fi
  ;;
manifest)
  ref="$3"
  down
  denied "$ref" inspect
  [ -e "$D/remote/$(enc "$ref")" ] || { echo "no such manifest: $ref" >&2; exit 1; }
  echo "{}"
  ;;
*)
  echo "fakedocker: unexpected command: $*" >&2
  exit 64
  ;;
esac
