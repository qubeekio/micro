#!/bin/sh
# Run in the builder after make build, with the same Go toolchain and cache.
set -eu
export LC_ALL=C
out=${1:?expected a new output directory}
mkdir "$out"
mkdir "$out/go"
root=$(go env GOROOT)
cp "$root/LICENSE" "$root/PATENTS" "$out/go/"
go version -m ./micro > "$out/build.txt"
awk '$1 == "=>" {exit 1} $1 == "dep" {print $2, $3}' "$out/build.txt" > "$out/modules.txt"
test -s "$out/modules.txt"
while read -r mod version; do
    src=$(go list -mod=readonly -m -f '{{.Dir}}' "$mod")
    test -d "$src"
    test "${src##*@}" = "$version"
    dest="$out/modules/$mod"
    mkdir -p "$dest"
    license=false
    for file in "$src"/*; do
        test -f "$file" || continue
        case ${file##*/} in
            LICENSE|LICENSE.*|License|License.*|COPYING|COPYING.*) license=true ;;
            NOTICE*|PATENTS*|COPYRIGHT*|LICENSE-*) ;;
            *) continue ;;
        esac
        test -s "$file"
        cp "$file" "$dest/"
    done
    if ! "$license"; then
        echo "Missing license for $mod $version" >&2
        exit 1
    fi
    case $mod in
        filippo.io/edwards25519)
            sed -n '/Copyright .*fiat-crypto Authors/,/POSSIBILITY OF SUCH DAMAGE\./{s|^//     ||;s|^//$||;p;}' "$src/scalar.go" > "$dest/fiat-crypto.txt"
            grep -q 'POSSIBILITY OF SUCH DAMAGE\.' "$dest/fiat-crypto.txt" ;;
        github.com/go-sql-driver/mysql)
            echo "Unmodified MPL-2.0 source: https://proxy.golang.org/$mod/@v/$version.zip" > "$dest/SOURCE.txt" ;;
    esac
done < "$out/modules.txt"
