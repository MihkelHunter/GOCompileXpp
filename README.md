# GOCompileXpp

A Go rewrite of [xppc](https://github.com/MihkelHunter/xppProjCompiler), the AX2012 X++ tool that turns an
`.xpo` export into a folder with **one `.xpp` file per method** and builds it back into one `.xpo`.
The Go version is a single `xppc.exe`, so there's no Node.js or PowerShell script to install.

Status:
1. **Done:** port of `xppc` (`unpack`, `build`, `init`, `new`, `roundtrip`). Its output is byte-identical to the JS version (see Parity).
2. **Next:** `xppc ax`, a port of `ax-compile.ps1` that imports and compiles a project in an AX AOS headlessly.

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

## Tests

```powershell
go test ./...
```

The unit tests use `internal/xppc/testdata/XppcCompileRunner.xpo`, a generic helper class with no company code.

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
