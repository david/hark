#!/usr/bin/env bash
# Installs or updates hark from an unpacked release: ./install.sh --help
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: ./install.sh --server | --client

Install or update hark from this unpacked release, for the user who runs it.
The programs go into ~/.local/bin and, on a server, the systemd user units into
~/.config/systemd/user. Run it again at any time: it changes only what differs.
It never uses sudo.

  --server  This machine runs hark's sessions. Installs every hark program and
            the units, and in ~/.local/share/hark an example of each settings
            file and a record of what was installed.
  --client  This machine only talks to a hark server on another one. Installs
            hark and hark-tui, and nothing else.

The units belong to hark, so an update replaces them. One that isn't what the
last install put there is kept beside the new one as NAME.old, or as NAME.old.1,
.2 and so on if that is taken: nothing kept is overwritten. A unit that is a
symlink is kept too, and what it points to is left as it is.

It never touches ~/.config/hark (settings, token, system prompt) or the
database, and never enables, starts, stops or restarts anything. It checks everything
first, then prints each change as it makes it, then the commands left to run.

Exit status: 0 done, or nothing to do; 1 an error; 2 wrong usage.
EOF
}

die() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

mode=
for arg in "$@"; do
  case $arg in
    -h | --help)
      usage
      exit 0
      ;;
    --server | --client)
      if [ -n "$mode" ] && [ "$mode" != "${arg#--}" ]; then
        printf 'error: give --server or --client, not both\n' >&2
        exit 2
      fi
      mode=${arg#--}
      ;;
    *)
      printf 'error: unknown argument %s; see ./install.sh --help\n' "$arg" >&2
      exit 2
      ;;
  esac
done
if [ -z "$mode" ]; then
  printf 'error: say what this machine is: --server or --client\n\n' >&2
  usage >&2
  exit 2
fi

src=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
case ${HOME-} in
  /*) ;;
  *) die "HOME is not set to an absolute path" ;;
esac
bin=$HOME/.local/bin
share=$HOME/.local/share/hark
record=$share/installed

ctl() { systemctl --user "$@" 2>/dev/null; }

units=$HOME/.config/systemd/user
settings=$HOME/.config/hark/hark.toml

# --- Checks: nothing is changed until all of them pass. ---

errors=()
warnings=()

for tool in cat chmod cp cut dirname flock grep id mkdir mktemp mv readlink rm sed sha256sum stat timeout uname; do
  command -v "$tool" >/dev/null || errors+=("$tool is not installed")
done
[ ${#errors[@]} -eq 0 ] || die "$(printf '%s; ' "${errors[@]}")install it first"

short() {
  case $1 in
    "$HOME"/*) printf '~%s' "${1#"$HOME"}" ;;
    *) printf '%s' "$1" ;;
  esac
}

field() { sed -n "s/^$1=//p" "$src/RELEASE"; }

programs=(hark hark-tui)
needed=(RELEASE bin/hark bin/hark-tui)
if [ "$mode" = server ]; then
  programs=()
  for path in "$src"/bin/*; do programs+=("${path##*/}"); done
  needed+=(copy-settings.sh bin/hark-claude bin/hark-compactor bin/hark-claude-compact doc/examples/hark.service doc/examples/hark-compactor.service doc/examples/hark.toml doc/examples/claude.toml doc/examples/compactor.toml doc/examples/titler.toml)
fi
for path in "${needed[@]}"; do
  [ -s "$src/$path" ] || die "$src/$path is missing: run install.sh from a whole unpacked release"
done
version=$(field version)
arch=$(field arch)

case $(uname -m) in
  x86_64 | amd64) machine=amd64 ;;
  aarch64 | arm64) machine=arm64 ;;
  *) machine=$(uname -m) ;;
esac
[ "$(uname -s)" = Linux ] || errors+=("hark runs on Linux only, and this is $(uname -s)")
[ "$machine" = "$arch" ] || errors+=("this release is for $arch, and this machine is $machine: download hark-linux-$machine.tar.gz, if there is one")
if [ "$(id -u)" = 0 ] && [ -n "${SUDO_USER-}" ]; then
  errors+=("don't use sudo: hark is installed for one user, so run this as the user who will use it")
fi

writable() {
  local dir=$1
  while [ ! -e "$dir" ]; do dir=$(dirname -- "$dir"); done
  [ -d "$dir" ] && [ -w "$dir" ] || errors+=("can't write to $(short "$1"): $(short "$dir") is not a directory you can write to")
}

# Each of these programs once had its settings in a table of hark.toml, and refuses to run on what is left there.
moved=(claude compactor titler)

has_settings() { [ -f "$1" ] && grep -q '^[[:space:]]*[^#[:space:]]' "$1"; }

left_in_hark_toml() {
  local line quote="[\"']?" top=yes inside=
  local name="$quote$1${quote}[[:space:]]*"
  [ -r "$settings" ] || return 1
  while read -r line || [ -n "$line" ]; do
    line=${line#$'\xef\xbb\xbf'}
    case $line in
      '' | '#'* | $'\r') ;;
      '['*)
        top=
        inside=
        if [[ $line =~ ^\[+[[:space:]]*${name}[].] ]]; then inside=yes; fi
        ;;
      *)
        if [ -n "$inside" ]; then return 0; fi
        if [ -n "$top" ] && [[ $line =~ ^${name}[.=] ]]; then return 0; fi
        ;;
    esac
  done <"$settings"
  return 1
}

writable "$bin"
if [ "$mode" = server ]; then
  writable "$units"
  writable "$share"
  manager=
  if environment=$(ctl show-environment); then
    manager=yes
    config=$(sed -n 's/^XDG_CONFIG_HOME=//p' <<<"$environment")
    if [ -n "$config" ] && [ ! "$config" -ef "$HOME/.config" ] && [ "$config" != "$HOME/.config" ]; then
      errors+=("systemd's user manager has XDG_CONFIG_HOME=$config, so it would not find the units in ~/.config: hark supports only ~/.config. Take it out of the manager's environment first")
    fi
  fi
  for name in "${moved[@]}"; do
    if left_in_hark_toml "$name" && ! has_settings "${settings%/*}/$name.toml"; then
      errors+=("the settings in the [$name] table of $(short "$settings") aren't read any more: run $src/copy-settings.sh, which copies them to $(short "${settings%/*}/$name.toml") and shows none of them, or delete the table")
    fi
  done
  command -v systemctl >/dev/null || errors+=("systemctl was not found: a hark server runs as systemd user services. For a machine that only uses a server elsewhere, use --client")
fi

case ":$PATH:" in
  *":$bin:"*) ;;
  *) warnings+=("$(short "$bin") is not on your PATH, so 'hark' won't be found: add it in your shell's startup file, or log in again if that adds it once the directory exists") ;;
esac
other=$(command -v hark || true)
if [ -n "$other" ] && [ ! "$other" -ef "$bin/hark" ]; then
  warnings+=("another hark comes first on your PATH: $other")
fi
if [ "$mode" = server ]; then
  for tool in claude jq; do
    if ! PATH=$bin:/usr/bin:/usr/local/bin command -v "$tool" >/dev/null; then
      if found=$(command -v "$tool"); then
        warnings+=("$tool is $found, where hark's services don't look: add its directory to extra-path in $(short "$settings"), unless it's there")
      elif [ "$tool" = claude ]; then
        warnings+=("claude was not found: sessions fail until Claude Code is installed and logged in")
      else
        warnings+=("jq was not found: hark's agents use it to read hark's output, so install it")
      fi
    fi
  done
  token=$HOME/.config/hark/server-token.cred
  systemd=$(systemctl --version 2>/dev/null | sed -n '1s/^systemd \([0-9]*\).*/\1/p' || true)
  if [ -e "$token" ] && [ -n "$systemd" ] && [ "$systemd" -lt 258 ]; then
    warnings+=("hark's services won't start (status=243/CREDENTIALS) while $(short "$token") exists: only systemd 258 and later can decrypt it for a user service, and this is $systemd")
  fi
elif [ -e "$units/hark.service" ]; then
  warnings+=("this machine has a hark server's unit, $(short "$units/hark.service"). If it is a server, use --server: --client updates only hark and hark-tui, and leaves its other programs and the units old")
fi

# Two installs at once could each keep the other's half as the user's. The lock is on the home directory itself, so it
# leaves no file behind, and ends with this process.
exec 9<"$HOME"
flock -n -E 75 9 || {
  if [ $? = 75 ]; then
    errors+=("another install.sh is running for this user: wait for it to end")
  else
    warnings+=("can't lock $HOME on this file system: don't run two installs at once")
  fi
}

if [ ${#errors[@]} -gt 0 ]; then
  printf 'error: %s\n' "${errors[@]}" >&2
  printf 'Nothing was changed.\n' >&2
  exit 1
fi

# --- What differs. ---

digest() { sha256sum <"$1" | cut -d' ' -f1; }

recorded() {
  [ ! -f "$record" ] || sed -n "s|^\([0-9a-f]*\)  $1\$|\1|p" "$record"
}

exists() { [ -e "$1" ] || [ -L "$1" ]; }

# kept_units prints the kept units that are still there: the record has a line for each.
kept_units() {
  local path
  [ -f "$record" ] || return 0
  while read -r path; do
    if exists "$path"; then printf '%s\n' "$path"; fi
  done < <(sed -n 's/^kept  //p' "$record")
}

same() {
  if [ -L "$1" ] || [ -L "$2" ]; then
    [ -L "$1" ] && [ -L "$2" ] && [ "$(readlink -- "$1")" = "$(readlink -- "$2")" ]
  else
    [ -f "$1" ] && [ -f "$2" ] && [ "$(digest "$1")" = "$(digest "$2")" ]
  fi
}

sources=() targets=() keeps=()
new_record=

# consider SOURCE TARGET [KEEP_AS]: with KEEP_AS, a target that isn't what the last install put there is kept.
consider() {
  local source=$1 target=$2 keep=${3-} name now old=
  if exists "$target" && [ ! -L "$target" ]; then
    if [ ! -f "$target" ]; then
      die "$(short "$target") is in the way: it is a $(stat -c %F -- "$target"), and hark's is a regular file. Move it away. Nothing was changed."
    fi
    old=$(digest "$target") || old=
    [ -n "$old" ] || die "can't read $(short "$target"), so can't tell whether it has changes of yours. Make it readable, or move it away. Nothing was changed."
  fi
  if [ -n "$keep" ]; then
    name=$(short "$target")
    now=$(digest "$source")
    new_record+="$now  $name"$'\n'
  fi
  if same "$source" "$target"; then return; fi
  if ! exists "$target"; then
    keep=
  elif [ -n "$keep" ] && [ -n "$old" ] && [ "$old" = "$(recorded "$name")" ]; then
    keep=
  fi
  sources+=("$source")
  targets+=("$target")
  keeps+=("$keep")
}

for name in "${programs[@]}"; do consider "$src/bin/$name" "$bin/$name"; done
if [ "$mode" = server ]; then
  for path in "$src"/doc/examples/*.service; do
    consider "$path" "$units/${path##*/}" "$units/${path##*/}.old"
  done
  for name in hark "${moved[@]}"; do consider "$src/doc/examples/$name.toml" "$share/$name.example.toml"; done
fi

# --- Changes: everything is copied next to its target first, then renamed into place. ---

before="no hark"
if [ -e "$bin/hark" ]; then
  before=$("$bin/hark" --version 2>/dev/null | sed -n 's/.*"version":"\([^"]*\)".*/hark \1/p' || true)
  before=${before:-"a hark too old to tell its version"}
fi
printf 'hark %s (commit %s) for a %s. Installed until now: %s.\n' "$version" "$(field commit)" "$mode" "$before"
places="The programs go into $(short "$bin")"
if [ "$mode" = server ]; then places+=", and the systemd user units into $(short "$units")"; fi
printf '%s.\n' "$places"
if [ ${#warnings[@]} -gt 0 ]; then
  printf '\nWarnings:\n'
  printf -- '- %s\n' "${warnings[@]}"
fi

declare -A stages=()
changing=
finish() {
  local status=$?
  if [ ${#stages[@]} -gt 0 ]; then rm -rf -- "${stages[@]}"; fi
  if [ "$status" -ne 0 ]; then
    if [ -n "$changing" ]; then
      printf 'error: stopped halfway. Only the changes listed above were made, and each is complete, so hark still works. Fix the cause and run this again before you restart hark: it then says what to do first.\n' >&2
    else
      printf 'error: stopped before changing anything.\n' >&2
    fi
  fi
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP

# stage DIR sets $stage to a directory inside DIR, so that the last step is a rename within one file system. A
# directory of its own hides half-copied programs from hark, which runs any hark-* on PATH.
stage() {
  if [ -z "${stages[$1]-}" ]; then
    mkdir -p -- "$1"
    stages[$1]=$(mktemp -d "$1/.hark-install.XXXXXX")
  fi
  stage=${stages[$1]}
}

# keep TARGET AS copies TARGET to AS, or to AS.1, AS.2, ... if that is taken, and sets $kept to where it is. The
# copy is recorded first, so that a run cut off at any point leaves none that later runs don't tell of.
keep() {
  local n=0
  kept=$2
  while exists "$kept"; do
    if same "$1" "$kept" && grep -qxF -- "$kept" <<<"$(kept_units)"; then return; fi
    n=$((n + 1))
    kept=$2.$n
  done
  mkdir -p -- "$share"
  printf 'kept  %s\n' "$kept" >>"$record"
  stage "$(dirname -- "$2")"
  cp -Pp -- "$1" "$stage/kept"
  mv -T -- "$stage/kept" "$kept"
}

printf '\nChanges:\n'
for i in "${!sources[@]}"; do
  name=${targets[i]##*/}
  stage "$(dirname -- "${targets[i]}")"
  cp -- "${sources[i]}" "$stage/$name"
  case ${targets[i]} in
    "$bin"/*) chmod 755 "$stage/$name" ;;
    *) chmod 644 "$stage/$name" ;;
  esac
done

units_changed=
for i in "${!sources[@]}"; do
  target=${targets[i]}
  name=${target##*/}
  note=
  verb=added
  if exists "$target"; then verb=updated; fi
  changing=yes
  if [ -L "$target" ]; then note="it was a symlink to $(readlink -- "$target"), which is left as it is"; fi
  if [ -n "${keeps[i]}" ]; then
    keep "$target" "${keeps[i]}"
    note="${note:+$note; }the previous one is kept as $(short "$kept")"
  fi
  stage "$(dirname -- "$target")"
  mv -fT -- "$stage/$name" "$target"
  case $target in "$units"/*) units_changed=yes ;; esac
  printf -- '- %s %s%s\n' "$verb" "$(short "$target")" "${note:+ ($note)}"
done
while read -r path; do new_record+="kept  $path"$'\n'; done < <(kept_units)
if [ "$mode" = server ] && { [ ! -f "$record" ] || [ "$(cat "$record")"$'\n' != "$new_record" ]; }; then
  verb=added
  if [ -e "$record" ]; then verb=updated; fi
  changing=yes
  stage "$share"
  printf '%s' "$new_record" >"$stage/installed"
  mv -fT -- "$stage/installed" "$record"
  printf -- '- %s %s (what this script installed, for the next update)\n' "$verb" "$(short "$record")"
fi
[ -n "$changing" ] || printf 'none: everything was already in place\n'

# --- What is left to do. ---

step=0
do_next() {
  step=$((step + 1))
  printf '%d. %s\n' "$step" "$1"
  shift
  [ $# -eq 0 ] || printf '   %s\n' "$@"
}

if [ "$mode" = client ]; then
  printf '\nNext:\n'
  do_next "Point hark at the server, in your shell's startup file:" \
    'export HARK_SERVER=http://SERVER-ADDRESS:7070' \
    'and set HARK_SERVER_TOKEN to the server'\''s token, from a keyring rather than a plain file.'
  do_next "Check it: $(short "$bin/hark") server version" \
    "It prints the server's version; this machine now has $version."
  exit 0
fi

# state NAME prints systemd's word for it: only active is running. Between two crashes it is activating.
state() { ctl show -P ActiveState "$1.service" || true; }

enabled() { [ "$(ctl is-enabled "$1.service" || true)" = enabled ]; }

# outdated NAME: its unit was replaced and not loaded yet, or the file of its running program was replaced.
outdated() {
  local pid
  if [ "$(ctl show -P NeedDaemonReload "$1.service" || true)" = yes ]; then return 0; fi
  pid=$(ctl show -P MainPID "$1.service" || true)
  [[ $(readlink "/proc/$pid/exe") == *' (deleted)' ]]
}

# The commands name this machine's server, as HARK_SERVER may be set to another one.
socket=
if [ -r "$settings" ]; then
  socket=$(sed -n "s/^[[:space:]]*socket[[:space:]]*=[[:space:]]*[\"']\([^\"']*\)[\"'].*/\1/p" "$settings")
fi
socket=${socket:-${XDG_RUNTIME_DIR:-/run/user/$(id -u)}/hark.sock}
hark="HARK_SERVER=$socket $(short "$bin/hark")"

# keeps_turns: the running server, whose file may be gone by now, is one that a restart takes no turns from. An older one
# ignores the signal that the unit now restarts it with, or ends its turns on it.
keeps_turns() {
  local pid
  pid=$(ctl show -P MainPID hark.service || true)
  # Not grep -q: it leaves at the first match, and the program, cut off while it prints, would count as failed.
  [ "${pid:-0}" -gt 0 ] && timeout 5 "/proc/$pid/exe" server run --help 2>/dev/null | grep 'SIGUSR1 is for a restart: the turns go on' >/dev/null
}

soon="Don't leave it for long: the running server already uses the new hark for each bash command."
stop_hark() {
  local warning=(
    "WARNING: this cuts off every running turn, and none is resumed. See what is running first:"
    "$hark session list --children | jq '.[] | select(.status==\"running\") | {sessionId,title}'"
  )
  if [ -n "${HARK_SESSION_ID-}" ]; then
    warning+=("You are in a hark session, so it would cut off your own turn: ask the user to run it.")
  fi
  do_next "systemctl --user stop hark$1" "${warning[@]}" "${@:2}"
}
compactor_needed="hark-compactor is not optional: hark turns off Claude Code's own auto-compaction."
compactor_why="It must run before the server restarts: hark turns off Claude Code's own auto-compaction, so without it long sessions fill up."

# failing NAME STATE prints a step if it is neither running nor stopped.
failing() {
  local file=$settings
  if [ "$1" != hark ]; then file=${settings%/*}/${1#hark-}.toml; fi
  case $2 in
    active | inactive) ;;
    *)
      do_next "$1 is not running: systemd says $2. See why, and fix that first:" \
        "journalctl --user -u $1 -n 20 --no-pager" \
        "A mistake in $(short "$file") is a common cause."
      check=yes
      ;;
  esac
}

printf '\nNext, in this order:\n'
check=
restart=
mapfile -t pending < <(kept_units)
if [ ${#pending[@]} -gt 0 ]; then
  names=
  for path in "${pending[@]}"; do names+=" $(short "$path")"; done
  do_next "Carry over the settings in what was kept:$names" \
    "Settings in it, such as flags in ExecStart= or a PATH, no longer apply. Before going on, move those" \
    "that are missing there to hark.toml, compactor.toml or titler.toml, as the unit is, in" \
    "$(short "${settings%/*}"); $(short "$share") has an example of each with every setting." \
    "It may hold secrets: an agent asks the user which to move, without opening it." \
    "The kept file is the user's to delete: this step stays until it is gone."
fi
if [ -z "$manager" ]; then
  printf "(systemd's user manager can't be reached from here, so this doesn't know what is running. Run these as the user, in a login session.)\n"
  stop_hark '   # only if it was running before this install'
  do_next 'systemctl --user daemon-reload'
  do_next 'systemctl --user enable --now hark hark-compactor' "$compactor_needed"
  check=yes
else
  hark_state=$(state hark)
  compactor_state=$(state hark-compactor)
  failing hark "$hark_state"
  if [ "$hark_state" = active ]; then
    failing hark-compactor "$compactor_state"
    failing hark-titler "$(state hark-titler)"
  fi
  parts="hark hark-compactor"
  if [ "$hark_state" = active ]; then
    running=$(HARK_SERVER=$socket HARK_SESSION_TOKEN='' timeout 5 "$bin/hark" server version 2>/dev/null || true)
    if outdated hark || { [ -n "$running" ] && [ "$running" != "$("$bin/hark" --version)" ]; }; then
      restart=yes
      if ! keeps_turns; then
        stop_hark '' "$soon" "It is a version that a restart would do the same to. From this one on, turns go on during a restart."
        if [ "$(state hark-titler)" = active ]; then parts+=" hark-titler"; fi
        hark_state=inactive
      fi
    fi
  fi
  case $units_changed$(ctl show -P NeedDaemonReload hark.service hark-compactor.service hark-titler.service || true) in
    *yes*) do_next 'systemctl --user daemon-reload' ;;
  esac
  if [ "$hark_state" = inactive ]; then
    do_next "systemctl --user enable --now $parts" "$compactor_needed"
    check=yes
  else
    if [ "$compactor_state" != active ] || ! enabled hark-compactor; then
      do_next 'systemctl --user enable --now hark-compactor' "$compactor_why"
      check=yes
    fi
    if ! enabled hark; then do_next 'systemctl --user enable hark'; fi
    if [ "$hark_state" != active ]; then
      do_next 'systemctl --user reset-failed hark' "systemd refuses to start it after too many crashes, until this."
      do_next 'systemctl --user restart hark'
    else
      if [ -n "$restart" ]; then
        do_next 'systemctl --user restart hark' \
          "Running turns go on meanwhile. Only a compaction, or a command that hark run started, ends." \
          "$soon" \
          "It restarts hark-compactor and hark-titler too, if they are running."
        check=yes
      else
        if [ -z "$running" ]; then
          do_next "hark is active, but the server doesn't tell its version at $socket. See why:" \
            'journalctl --user -u hark -n 20 --no-pager'
          check=yes
        fi
        for name in hark-compactor hark-titler; do
          if [ "$(state "$name")" = active ] && outdated "$name"; then
            do_next "systemctl --user restart $name" "This cuts nothing off."
            check=yes
          fi
        done
      fi
    fi
  fi
fi
if [ -n "$check" ]; then
  do_next 'Ten seconds later, check it:' \
    'systemctl --user is-active hark hark-compactor   # active, twice' \
    "$hark server version   # $version"
fi
[ "$step" -gt 0 ] || printf 'nothing: the running server says it is hark %s\n' "$version"

notes=()
if ! exists "$settings"; then
  notes+=("There is no $(short "$settings"), so hark uses its defaults. $(short "$share/hark.example.toml") has every setting: copy it there to change one.")
fi
case $(state hark-titler) in '' | inactive) titler= ;; *) titler=yes ;; esac
if [ -z "$titler" ]; then
  notes+=("hark-titler, which names sessions, is not running. To use it, set llm in $(short "${settings%/*}/titler.toml"), then: systemctl --user enable --now hark-titler")
fi
if [ "$(loginctl show-user "$(id -un)" -P Linger 2>/dev/null || true)" != yes ]; then
  notes+=("hark stops when you log out, unless you run: loginctl enable-linger \"\$(id -un)\"")
fi
if [ ${#notes[@]} -gt 0 ]; then
  printf '\nOptional:\n'
  printf -- '- %s\n' "${notes[@]}"
fi
