# GOCompileXpp

A Go rewrite of [xppc](https://github.com/MihkelHunter/xppProjCompiler), the AX2012 X++ tool that turns an
`.xpo` export into a folder with **one `.xpp` file per method** and builds it back into one `.xpo`.
The Go version is a single `xppc.exe`, so there's no Node.js or PowerShell script to install.

Status:
1. **Done:** port of `xppc` (`unpack`, `build`, `init`, `new`, `roundtrip`). Its output is byte-identical to the JS version (see Parity).
2. **Done:** `xppc ax`, a port of `ax-compile.ps1` that imports and compiles a project in an AX AOS headlessly.
3. **Done:** editor files and a Claude Code skill for the Go version. The JS version (xppProjCompiler) stays as it is.

## Build

```powershell
go build -o bin\xppc.exe ./cmd/xppc
```

Usage is the same as the JS version:

```
xppc unpack <file.xpo> [outDir]     split an exported .xpo into a project folder
xppc build  [projectDir] [-o file]  build the project folder into one .xpo
xppc init   <ProjectName> [dir]     start an empty project folder
xppc new    <class|job> <Name> [projectDir]
xppc roundtrip <file.xpo>           unpack+build into a temp dir and compare
```

## Compile in AX: `xppc ax`

Imports a project into an AX 2012 AOS and compiles it with no AX window to click through. It prints
`\path(line,col): error|warning: message`. It drives the normal AX client (`Ax32.exe` with an autorun
script), so the AX 2012 client must be installed. **Use a dev environment**: every run imports into the AOT.

```powershell
# once: point it at your DEV client config, then install the helper class XppcCompileRunner
[Environment]::SetEnvironmentVariable('XPPC_AX_CONFIG', '\\server\share\AX6_DEV.axc', 'User')
xppc ax <this repo>\ax-runner -note "install compile helper"

xppc ax -note "why"                           # in a project folder: build, import, compile
xppc ax -noimport -element '\Classes\Foo'      # compile what's in the AOT
xppc ax -h                                     # all flags
```

Settings come from flags, then environment variables, then defaults:
- `XPPC_AX_CONFIG`: the client config. Required.
- `XPPC_AX_RUNNER`: the helper class name, if you imported it under your own prefix.
- `XPPC_AX_LOGDIR`: the log folder.
- `XPPC_AX32`: the path to `Ax32.exe`.

Variables saved with `SetEnvironmentVariable(..., 'User')` are read even by terminals opened before
they were set. The exit code is 0 when clean, 1 on compile errors, 2 if the helper class didn't run, and
3 if AX was never started: bad arguments, no config or `Ax32.exe`, a missing `.xpo`, or a project that does not build.

Every run adds a row to `<logdir>\imports.csv`, in the same format as `ax-compile.ps1`. It also keeps a folder
`runs\<time>_<project>\` with the exact `.xpo` imported, the autorun script, AX's logs and the compile result.

The helper class source is in `ax-runner/`, an xppc project with the class `XppcCompileRunner`. If you
import it under your own name, set `XPPC_AX_RUNNER` to that name.

## Editors

X++ is close enough to C# that the C# highlighters work well for most code. The editor files call
`xppc`, so put the folder holding `xppc.exe` on PATH.

**Neovim:** copy `editor/nvim/xpp.lua` to `%LOCALAPPDATA%\nvim\plugin\`, or to `lua\plugins\` with LazyVim.
It maps `*.xpp` to the `cs` filetype, highlights X++-only keywords and sets 4-space indents with CRLF.
It adds two commands, both with output in the quickfix list:
- `:XppBuild` builds the project.
- `:XppAx [note]` builds, imports and compiles it in AX.

If `xppc` on PATH is a different version, set `vim.g.xppc_cmd` to the exe's full path.
With LazyVim in `lua\plugins\`, the file also installs the C# tree-sitter parser. With `plugin\`, run
`:TSInstall c_sharp` once.

**Sublime Text:** copy `editor/sublime/C#.sublime-settings` and `editor/sublime/xppc.sublime-build` to
`%APPDATA%\Sublime Text\Packages\User\`. Merge the settings file if you already have one. `*.xpp` then opens as C#.
Choose Tools > Build System > xppc: Ctrl+B builds, and Ctrl+Shift+B offers "Compile in AX".

## Claude Code

`claude/skills/xpp-ax2012/SKILL.md` teaches Claude Code how to work with xppc:
- unpack instead of editing raw `.xpo` files, edit `.xpp` files and build;
- write AX2012-compatible X++;
- when `XPPC_AX_CONFIG` is set, compile in AX with `xppc ax` and fix the compiler errors itself, writing
  a note for the import log.

Install it for yourself:

```powershell
Copy-Item -Recurse claude\skills\xpp-ax2012 "$env:USERPROFILE\.claude\skills\"
```

To share it, copy it to `<repo>\.claude\skills\xpp-ax2012\` in a code repo instead. Edit `SKILL.md` to add your
team's conventions, such as naming prefixes and the change-marker format.

## Tests

```powershell
go test ./...
```

The unit tests use `internal/xppc/testdata/XppcCompileRunner.xpo`, a generic helper class with no company code.
The `xppc ax` tests use the test binary itself as a stand-in `Ax32.exe`, so they don't need AX.

### Parity with the JS version

The parity tests run both implementations on every `.xpo` under a folder of real exports. They compare
the unpacked folders, the built `.xpo` and the warnings. They do this for the unchanged project and
again after a set of edits: added and deleted methods, new elements, a deleted element and a stray file.
They also check that new methods are sorted the same way as Node's `localeCompare`.

```powershell
$env:XPPC_JS = 'C:\path\to\xppProjCompiler\xppc.js'
$env:XPPC_PARITY_CORPUS = 'C:\path\to\folder\with\exports'
go test ./internal/xppc -run Parity -v
```

The exports stay outside the repo: `*.xpo` is git-ignored, because AX exports are company code.

## Differences from the JS version

- **Bytes that aren't valid UTF-8 are kept as they are.** Node replaced them with U+FFFD, so such files
  couldn't round-trip.
- **`roundtrip` removes its temp folder when the files match.** The JS version always kept it.
  `roundtrip` also says so when only the BOM or line endings differ.
- **Clearer errors for a broken `xppproj.json`,** where Node printed a stack trace.

`internal/xppc/jsutil.go` collects the JavaScript behaviour that the output depends on: JS whitespace in
`\s` and `trim()`, `+string` number parsing, `localeCompare` ordering and `JSON.stringify` formatting.
