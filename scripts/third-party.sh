#!/bin/sh
# third-party.sh > THIRD-PARTY.txt: the licenses of everything that is linked
# into the released programs. Start it in the folder of the repository. It needs
# Go, and fails if a library has no license or one of the GNU family.
set -eu
export CGO_ENABLED=0 LC_ALL=C # the same order everywhere
tab=$(printf '\t')
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# The platforms of .github/workflows/release-please.yml
for arch in amd64 arm64 arm 386; do
  # shellcheck disable=SC2016 # for go list
  GOOS=linux GOARCH=$arch go list -deps -f '{{$d := .Dir}}{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{"\t"}}{{$d}}{{"\t"}}{{.Dir}}{{end}}{{end}}' . >> "$tmp/list"
done
sort -u "$tmp/list" > "$tmp/packages"

go=$(go env GOROOT)/LICENSE
[ -s "$go" ] || { echo "no license: $go" >&2; exit 1; }

# Each line: a name and the file of a license. What holds for a package is in its
# folder and in those above it, up to that of its module.
printf 'Go %s, standard library and runtime\t%s\n' "$(go env GOVERSION | sed 's/^go//')" "$go" > "$tmp/files"
while IFS=$tab read -r module dir root; do
  while :; do
    for f in "$dir"/LICEN[CS]E* "$dir"/COPYING* "$dir"/NOTICE*; do
      [ ! -f "$f" ] || printf '%s\t%s\n' "$module" "$f"
    done
    [ "$dir" != "$root" ] || break
    dir=${dir%/*}
  done
done < "$tmp/packages" | sort -u >> "$tmp/files"

cut -f1 "$tmp/packages" | sort -u | while read -r module; do
  grep -q "^$module$tab" "$tmp/files" || { echo "no license: $module" >&2; exit 1; }
done
while IFS=$tab read -r name f; do
  if grep -qi 'GENERAL PUBLIC LICENSE' "$f"; then
    echo "look at the license of $name: $f" >&2
    exit 1
  fi
  printf '%s\t%s\t%s\n' "$(tr -d '\r' < "$f" | cksum | tr ' ' -)" "$name" "$f"
done < "$tmp/files" > "$tmp/sums"

line() { printf '%s\n' --------------------------------------------------------------------------------; }
echo "DNSTM is released under the MIT License. Its program contains the software below, each part under its own license."
# Each text only once, with all names it belongs to
cut -f1 "$tmp/sums" | awk '!seen[$0]++' | while read -r sum; do
  echo
  line
  awk -F'\t' -v s="$sum" '$1 == s && !seen[$2]++ {print $2}' "$tmp/sums"
  line
  echo
  tr -d '\r' < "$(awk -F'\t' -v s="$sum" '$1 == s {print $3; exit}' "$tmp/sums")"
done

# Data in two of the libraries, whose licenses are only named in their code
if grep -q '/publicsuffix	' "$tmp/packages"; then
  echo
  line
  cat << 'END'
The Public Suffix List, in golang.org/x/net/publicsuffix
--------------------------------------------------------------------------------

The list is subject to the terms of the Mozilla Public License, v. 2.0, which is
at https://mozilla.org/MPL/2.0/. Its source is at
https://publicsuffix.org/list/public_suffix_list.dat.
END
fi
if grep -q '^github.com/rivo/uniseg ' "$tmp/packages"; then
  echo
  line
  cat << 'END'
Unicode data, in github.com/rivo/uniseg
--------------------------------------------------------------------------------

The data is made from files of Unicode, Inc. Its license is at
https://www.unicode.org/license.html.
END
fi
