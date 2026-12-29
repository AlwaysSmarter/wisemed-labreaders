#!/usr/bin/env bash
set -euo pipefail

if (( $# > 1 )) || [[ $# == 1 && $1 != --check ]]; then
  echo "Utilizare: $0 [--check]" >&2
  exit 2
fi
docker_cmd=(docker)
if (( EUID != 0 )); then docker_cmd=(sudo docker); fi

report() {
  "${docker_cmd[@]}" system df
  df -h / "$root"
}

root=$("${docker_cmd[@]}" info --format '{{.DockerRootDir}}')
echo "Înainte de curățare"
report
"${docker_cmd[@]}" ps -a --format 'table {{.Names}}\t{{.Image}}\t{{.Status}}'
"${docker_cmd[@]}" image ls

cat <<'NOTICE'
Curățarea se aplică tuturor serviciilor de pe server și șterge
  - toate containerele oprite, inclusiv datele din stratul lor inscriptibil
  - imaginile nefolosite după ștergerea containerelor, inclusiv backupurile pentru rollback
  - cache-ul de build neutilizat

Containerele pornite și volumele se păstrează.
Rulează scriptul când nu se fac actualizări sau builduri.
NOTICE
if [[ ${1:-} == --check ]]; then
  echo "Doar verificare. Nu s-a șters nimic."
  exit 0
fi
if ! read -r -p 'Scrie DA pentru curățare: ' answer || [[ $answer != DA ]]; then
  echo "Curățare anulată."
  exit 0
fi

"${docker_cmd[@]}" container prune -f
"${docker_cmd[@]}" image prune -a -f
"${docker_cmd[@]}" builder prune -a -f

echo "După curățare"
report
