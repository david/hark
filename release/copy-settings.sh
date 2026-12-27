#!/bin/sh
# Copies the settings of Claude Code, hark-compactor and hark-titler from their tables in ~/.config/hark/hark.toml, where
# they once were, to files of their own next to it. It is safe to repeat, and shows no setting, as it may be secret.
set -eu
umask 077
dir=$HOME/.config/hark
[ -e "$dir/hark.toml" ] || exit 0
if [ ! -r "$dir/hark.toml" ]; then
  echo "error: can't read $dir/hark.toml, so nothing is copied" >&2
  exit 1
fi
status=0
for name in claude compactor titler; do
  new=$dir/$name.toml
  if grep -qs '^[[:space:]]*[^#[:space:]]' "$new"; then
    echo "$new has settings already, so it is left as it is"
    continue
  fi
  # It reads lines, not TOML, so it stops at any that could mean something else than it takes them for: a table's name in
  # another form, or a string of several lines, which may have what looks like a heading. It prints the table's own keys
  # before those of the tables in it, as they would otherwise be taken for a part of these.
  if table=$(LC_ALL=C awk -v name="$name" '
    function refuse() { refused = 1; print NR; exit 3 }
    BEGIN { written = "[\"\047]?" name "[\"\047]?[ \t]*" }
    NR == 1 { sub(/^\357\273\277/, "") }
    {
      open = double % 2 || single % 2
      double += here = gsub(/"""/, "&")
      single += also = gsub(/\047\047\047/, "&")
    }
    /^[ \t]*\[/ {
      headings = 1
      on = $0 ~ ("^[ \t]*\\[" name "(\\.[A-Za-z0-9_-]+)?\\][ \t\r]*(#.*)?$")
      if (on ? open : $0 ~ ("^[ \t]*\\[+[ \t]*" written "[].]")) refuse()
      inner = $0 ~ ("^[ \t]*\\[" name "\\.") && sub("\\[" name "\\.", "[")
      if (on && inner) tables = tables $0 "\n"
      next
    }
    !headings && $0 ~ ("^[ \t]*" written "[.=]") { refuse() }
    !on { next }
    here || also { refuse() }
    /^[ \t]*[^# \t\r]/ { set = 1 }
    inner { tables = tables $0 "\n"; next }
    { keys = keys $0 "\n" }
    END { if (set && !refused) print keys tables }
  ' "$dir/hark.toml"); then
    [ -n "$table" ] || continue
    [ ! -e "$new" ] || chmod go-rwx "$new"
    [ ! -s "$new" ] || echo >>"$new"
    printf '%s\n' "$table" >>"$new"
    echo "copied the settings of the [$name] table of $dir/hark.toml to $new"
  else
    status=1
    cat >&2 <<END
error: the [$name] table of $dir/hark.toml isn't copied: line $table can't be copied with certainty.
Nothing was written to $new. Copy the settings there by hand: leave out the heading [$name], and the "$name." that a
heading or key begins with, and put the keys that are under no other heading first. They may be secret, so an agent
asks the user to do it.
END
  fi
done
exit $status
