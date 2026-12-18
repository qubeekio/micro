# Third-party notices

Micro's Apache 2.0 license does not replace the licenses of its dependencies.
Linux archives include `third_party_licenses/` next to the executable. In Docker,
look under `/usr/share/doc/micro/`.

## Go executable

The [build script](.github/licenses.sh) reads the compiled executable's module list.
`modules.txt` lists the versions included in that build. `go/` contains the Go
license and patent grant. `modules/` contains each module's license and related
notices, including the fiat-crypto terms for edwards25519.

The Go MySQL driver is covered by MPL 2.0. Its `SOURCE.txt` links to the exact
unmodified source distributed in the binary. Recipients retain their MPL rights.
The go-sqlite3 driver bundles the [public-domain SQLite core](https://sqlite.org/copyright.html).

## Native libraries

Micro dynamically links [libvips](https://github.com/libvips/libvips) (LGPL 2.1 or later).
You may replace it with a compatible modified library and reverse engineer for
debugging those modifications. Linux archives use the system library.

The Alpine image includes musl and image codecs. See `third_party_licenses/native/`
for the musl notice and GPL and LGPL texts. `alpine-packages.json` lists installed
versions, licenses and origins. Use the recorded commits to locate build recipes
in [aports](https://gitlab.alpinelinux.org/alpine/aports) and [upstream sources](https://distfiles.alpinelinux.org/distfiles/v3.25/).
The inventory is not a source distribution or a written source offer.

## README badges

Database marks are adapted from [Simple Icons 16.41.0](https://github.com/simple-icons/simple-icons/tree/16.41.0)
([CC0](https://github.com/simple-icons/simple-icons/blob/16.41.0/LICENSE.md),
[disclaimer](https://github.com/simple-icons/simple-icons/blob/16.41.0/DISCLAIMER.md)).
They identify compatible software and do not imply endorsement.
