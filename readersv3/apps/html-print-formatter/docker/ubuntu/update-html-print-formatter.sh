#!/usr/bin/env bash
# Standalone Ubuntu updater for the existing Compose service.
set -Eeuo pipefail
umask 077
export LC_ALL=C
check=false
if [[ ${1:-} == --check ]]; then check=true; shift; fi
version=${1:-latest}
[[ $# -le 1 && ( $version == latest || $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ) ]] || { echo "Usage: $0 [--check] [latest|X.Y.Z]" >&2; exit 2; }
app=wisemed-html-print-formatter
service=html-print-formatter
name=${HPF_CONTAINER:-ubuntu-html-print-formatter-1}
case $(uname -m) in x86_64) arch=amd64;; arm64|aarch64) arch=arm64;; *) exit 2;; esac
die() { echo "$*" >&2; exit 1; }
cache=${XDG_CACHE_HOME:-$HOME/.cache}/$app-update
mkdir -p "$cache"
exec 9>"$cache/update.lock"
flock -n 9 || die 'Another update is running'
docker_cmd=(docker)
if ! docker info >/dev/null 2>&1; then
 if (( EUID != 0 )); then docker_cmd=(sudo docker); fi
 "${docker_cmd[@]}" info >/dev/null
fi
label() { "${docker_cmd[@]}" inspect -f "{{index .Config.Labels \"com.docker.compose.$1\"}}" "$name"; }
project=$(label project)
[[ -n $project && $(label service) == "$service" ]] || die 'Unexpected Compose service'
directory=$(label project.working_dir)
[[ $directory == /* ]] || die 'Missing Compose working directory'
compose=("${docker_cmd[@]}" compose --project-directory "$directory" -p "$project")
IFS=, read -ra files <<< "$(label project.config_files)"
for file in "${files[@]}"; do
 [[ $file == /* ]] || die "Invalid Compose path: $file"
 compose+=(-f "$file")
done
old=$("${docker_cmd[@]}" inspect -f '{{.Image}}' "$name")
volume=$("${docker_cmd[@]}" inspect -f '{{range .Mounts}}{{if eq .Destination "/app/deployments"}}{{.Name}}{{end}}{{end}}' "$name")
[[ -n $volume ]] || die 'Missing named deployments volume'
"${docker_cmd[@]}" exec "$name" test -r /app/deployments/config.yaml
"${compose[@]}" config --format json | python3 -c '
import json,sys
c=json.load(sys.stdin)
s=c["services"]["html-print-formatter"]
v=[m for m in s["volumes"] if m["target"]=="/app/deployments"]
if len(v)!=1 or c["volumes"][v[0]["source"]]["name"]!=sys.argv[1]: sys.exit("Volume mismatch")
if s["image"]!="wisemed-html-print-formatter:local": sys.exit("Unexpected Compose image")
p=s["ports"]
if len(p)!=1 or p[0].get("host_ip")!="127.0.0.1" or str(p[0]["published"])!="19113" or p[0]["target"]!=19113: sys.exit("Unexpected port mapping")
' "$volume"
work=$(mktemp -d)
export HPF_SOCKET="$work/ssh"
cleanup() {
 if [[ -S $HPF_SOCKET ]]; then
  ssh -F /dev/null -S "$HPF_SOCKET" -O exit git@github.com 2>/dev/null || true
 fi
 rm -rf "$work"
}
trap cleanup EXIT
export HPF_KEY=${HPF_KEY:-$HOME/.ssh/github_dockers}
[[ -r $HPF_KEY ]] || die "Missing SSH key: $HPF_KEY"
export GIT_SSH_COMMAND='ssh -F /dev/null -o ControlMaster=auto -o ControlPersist=60s -S "$HPF_SOCKET" -o IdentitiesOnly=yes -i "$HPF_KEY"'
git clone --depth 1 --filter=blob:none --no-checkout git@github.com:AlwaysSmarter/dockers.git "$work/repo"
(
 cd "$work/repo"
 git ls-tree -r --name-only HEAD | grep -Ex "$app-[0-9]+\\.[0-9]+\\.[0-9]+-linux-$arch\\.tar\\.gz\\.sha256" | sort -V > candidates || die 'No compatible release'
 if [[ $version == latest ]]; then
  file=$(tail -1 candidates)
 else
  file="$app-$version-linux-$arch.tar.gz.sha256"
  grep -Fxq "$file" candidates || die 'Release not found'
 fi
 archive=${file%.sha256}
 git checkout HEAD -- "$file" "$archive.part-*"
 [[ -f $file && ! -L $file ]] || die 'Invalid checksum file'
 parts=("$archive".part-*)
 for part in "${parts[@]}"; do
  [[ -f $part && ! -L $part && ${part##*.} =~ ^part-[a-z]{2}$ ]] || die 'Invalid archive part'
 done
 diff -u <(printf '%s\n' "${parts[@]}") <(awk '{print $2}' "$file")
 sha256sum --strict -c "$file"
 release=${archive#"$app"-}
 echo "${release%-linux-*}" > "$work/version.selected"
 if "$check"; then cat "${parts[@]}" | gzip -t
 else cat "${parts[@]}" | gzip -dc | "${docker_cmd[@]}" load; fi
)
version=$(cat "$work/version.selected")
image="$app:$version-release"
echo "Release: $image, project: $project, volume: $volume"
if "$check"; then exit 0; fi
[[ $("${docker_cmd[@]}" image inspect -f '{{.Os}}/{{.Architecture}}' "$image") == linux/"$arch" ]] || die 'Wrong architecture'
new=$("${docker_cmd[@]}" image inspect -f '{{.Id}}' "$image")
deploy() {
 "${docker_cmd[@]}" tag "$1" "$app:local" &&
 "${compose[@]}" up -d --no-deps --no-build --pull never --wait --wait-timeout 120 "$service" &&
 [[ $("${docker_cmd[@]}" inspect -f '{{.Image}} {{.State.Health.Status}}' "$name") == "$1 healthy" ]]
}
"${docker_cmd[@]}" tag "$old" "$app:backup-$(date -u +%Y%m%d-%H%M%S)"
if ! deploy "$new"; then
 echo 'Deployment failed. Restoring previous image.' >&2
 deploy "$old" || die "Rollback failed. Previous image: $old"
 die 'Previous image restored and healthy'
fi
echo "Healthy: $image"
