# Host-only operations. Sourced by ./ywha after setting up Docker access.

admin_caps=(--cap-drop ALL --cap-add DAC_OVERRIDE --cap-add CHOWN --cap-add FOWNER)
admin_run() {
  docker run --rm -i --network none --read-only --user 0:0 "${admin_caps[@]}" "$@"
}
resolve_operation_paths() {
  local cfg lines
  cfg=$("${compose[@]}" config --format json)
  lines=$(printf '%s' "$cfg" | python3 -c 'import json,sys,os; c=json.load(sys.stdin); print(os.path.dirname(next(v["source"] for v in c["services"]["web"]["volumes"] if v["target"]=="/state"))); print(c["name"]+"-worker")')
  mapfile -t operation_paths <<< "$lines"
  operation_data="${operation_paths[0]}"
  admin_image="${operation_paths[1]}"
 operation_installation="${admin_image%-worker}"
  [[ "$operation_data" == /* && "$operation_data" != / && "$operation_data" != *,* ]]
}
need_admin_image() {
  docker image inspect "$admin_image" >/dev/null 2>&1 || "${compose[@]}" build worker
}
managed_workloads() {
  docker ps --filter 'label=ywha.managed=true' --filter "label=ywha.installation=$operation_installation" --format '{{.Names}}' |
    awk '/^ywha-[a-f0-9]{32}(-[a-zA-Z0-9_-]+)?$|^ywha-build-[a-f0-9]{32}$/'
}
managed_volumes() {
  docker volume ls --filter 'label=ywha.managed=true' --filter "label=ywha.installation=$operation_installation" --format '{{.Name}}' |
    awk '/^ywha-[a-f0-9]{32}-[a-zA-Z0-9_-]+$/'
}
export_volume() {
  admin_run --mount "type=volume,src=$1,dst=/volume,readonly" --entrypoint /bin/tar "$admin_image" -C /volume -cpf - . </dev/null
}
import_volume() {
  local volume=$1
  # A read-only rootfs and a single volume mount isolate the restore utility.
  docker volume inspect "$volume" >/dev/null 2>&1 ||
    docker volume create --label ywha.managed=true --label "ywha.installation=$operation_installation" "$volume" >/dev/null
  local label
  label=$(docker volume inspect --format '{{index .Labels "ywha.managed"}}' "$volume")
  [[ "$label" == true ]]
  admin_run --mount "type=volume,src=$volume,dst=/volume" --entrypoint /bin/sh "$admin_image"     -ec 'find /volume -mindepth 1 -maxdepth 1 -exec rm -rf -- {} +; exec tar -C /volume -xpf -'
}
capture_named_volumes() {
  local destination=$1 volume
  while IFS= read -r volume; do
    [[ -n "$volume" ]] || continue
    export_volume "$volume" > "$destination/$volume.tar" || return
  done < <(managed_volumes)
}
restore_named_volumes() {
  local source=$1 file volume
  [[ -d "$source" ]] || return 0
  for file in "$source"/ywha-*.tar; do
    [[ -f "$file" && ! -L "$file" ]] || continue
    volume=${file##*/};volume=${volume%.tar}
    [[ "$volume" =~ ^ywha-[a-f0-9]{32}-[a-zA-Z0-9_-]+$ ]] || return 1
    import_volume "$volume" < "$file" || return
  done
}
quiesce() {
  was_running=()
  workloads=()
  mapfile -t was_running < <("${compose[@]}" ps --status running --services)
  "${compose[@]}" stop -t 45 worker web || return
  mapfile -t workloads < <(managed_workloads)
  if ((${#workloads[@]})); then docker stop -t 20 "${workloads[@]}" >/dev/null || return; fi
  "${compose[@]}" stop -t 15 proxy || return
}
resume_previous() {
  if ((${#workloads[@]})); then docker start "${workloads[@]}" >/dev/null || return; fi
  if ((${#was_running[@]})); then "${compose[@]}" start "${was_running[@]}" >&2 || return; fi
}
do_backup() (
  local out=$1 recipient=${2:-} scratch result
  local -a was_running=() workloads=()
  umask 077
  resolve_operation_paths
  need_admin_image
  out=$(realpath -m -- "$out")
  [[ "$out" != "$operation_data" && "$out" != "$operation_data/"* && ! -e "$out" ]]
  mkdir -p -- "$(dirname -- "$out")"
  scratch=$(mktemp -d -- "$(dirname -- "$out")/.ywha-backup.XXXXXXXX")
  trap 'result=$?; resume_previous || result=1; if [[ -d "$scratch" ]]; then rm -rf -- "$scratch"; fi; exit "$result"' EXIT
  printf 'Pausing publications and workloads for a consistent backup.\n' >&2
  quiesce
  sudo_if_needed install -d -m 0700 -- "$operation_data/volumes"
  mkdir -- "$scratch/volumes"
  capture_named_volumes "$scratch/volumes"
  admin_run --mount "type=bind,src=$operation_data,dst=/backup,readonly"     --mount "type=bind,src=$scratch/volumes,dst=/backup/volumes,readonly" "$admin_image"     admin backup-write /backup "$recipient" </dev/null > "$scratch/archive"
  # A hard link fails if another process has already created the requested filename.
  ln -- "$scratch/archive" "$out"
  printf '%s\n' "$out"
)
do_restore() (
  local source=$1 key_file=${2:-} scratch stage previous status swapped=0 quiesced=0 vol_changed=0
  local -a key_mount=() was_running=() workloads=()
  umask 077
  resolve_operation_paths
  need_admin_image
  source=$(realpath -e -- "$source")
  if [[ -n "$key_file" ]]; then
    key_file=$(realpath -e -- "$key_file")
    [[ "$key_file" != *,* ]]
    key_mount=(--mount "type=bind,src=$key_file,dst=/restore-key,readonly")
    key_file=/restore-key
  fi
  mkdir -p -- "$(dirname -- "$operation_data")"
  scratch=$(mktemp -d -- "$(dirname -- "$operation_data")/.ywha-restore.XXXXXXXX")
  stage="$scratch/new"
  previous="$scratch/previous"
  mkdir -- "$stage" "$scratch/old-volumes"
  trap '
    status=$?
    if (( status != 0 && quiesced )); then
      "${compose[@]}" stop -t 15 worker web proxy >&2 || true
      if (( swapped )); then
        sudo_if_needed mv -- "$operation_data" "$scratch/failed"
        if [[ -e "$previous" ]]; then sudo_if_needed mv -- "$previous" "$operation_data"; fi
      fi
      if ((vol_changed)); then restore_named_volumes "$scratch/old-volumes" || true; fi
      resume_previous || true
      printf "Restore failed. Recovery files preserved in %s\n" "$scratch" >&2
    elif ((status!=0)); then
      sudo_if_needed rm -rf -- "$scratch"
    fi
    exit "$status"
  ' EXIT
  admin_run "${key_mount[@]}" --mount "type=bind,src=$stage,dst=/restore" "$admin_image"     admin backup-extract /restore "$key_file" < "$source"
  sudo_if_needed chmod 0755 -- "$stage"
  printf 'Snapshot verified; pausing the existing installation.\n' >&2
  quiesced=1
  quiesce
  capture_named_volumes "$scratch/old-volumes"
  vol_changed=1
  restore_named_volumes "$stage/volumes"
  if [[ -e "$operation_data" ]]; then sudo_if_needed mv -- "$operation_data" "$previous"; fi
  swapped=1
  sudo_if_needed mv -- "$stage" "$operation_data"
  # The old snapshot and named volumes are kept in the private scratch directory.
  ./ywha up >&2
  printf 'Restored. Previous state and volume snapshots: %s\n' "$scratch"
)
