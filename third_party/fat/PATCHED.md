# github.com/soypat/fat v0.2.1, patched

A copy of the library sources (tests left out), kept as a package of this
module: the replace directive and the nested go.mod were dropped so that
outside modules import this patched code too (Go applies a dependency's
replace directives only in its own top-level build).

One change, in `lfn.go` (`create_name`):
opening a file checked every UTF-16 code unit of its name, cut to a byte,
against the short-name forbidden set `:+,/\|;="<>[]*?`. So names with many
non-ASCII letters (U+043C "м" becomes '<') or with a comma, plus, semicolon,
equals sign or brackets could be listed but not opened. The check now looks
at ASCII characters only, against the long-name set `:/\|"<>*?`.

Drop this copy and the replace directive once the library handles these
names itself.
