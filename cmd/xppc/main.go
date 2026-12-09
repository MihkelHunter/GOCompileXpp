// Command xppc converts between AX2012 .xpo exports and a folder with one .xpp file per method.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/MihkelHunter/GOCompileXpp/internal/xppc"
)

const usage = `xppc - AX2012 X++ folder <-> .xpo

  xppc unpack <file.xpo> [outDir]     split an exported .xpo into a project folder
  xppc build  [projectDir] [-o file]  build the project folder into one .xpo
  xppc init   <ProjectName> [dir]     start an empty project folder
  xppc new    <class|job> <Name> [projectDir]
                                      scaffold a new element
  xppc roundtrip <file.xpo>           unpack+build into a temp dir and compare
  xppc ax [projectDir] [flags]        import and compile in an AX AOS (xppc ax -h)`

func main() { os.Exit(run(os.Args[1:])) }

func run(argv []string) int {
	if len(argv) == 0 {
		fmt.Println(usage)
		return 0
	}
	if argv[0] == "ax" {
		return runAx(argv[1:], os.Stdout, os.Stderr)
	}
	cmd, args := argv[0], append([]string(nil), argv[1:]...)
	// -o <file> may appear anywhere after the command.
	out := ""
	for i, a := range args {
		if a == "-o" {
			if i+1 < len(args) {
				out = args[i+1]
			}
			args = append(args[:i], args[min(i+2, len(args)):]...)
			break
		}
	}
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}

	t := &xppc.Tool{Out: os.Stdout, Err: os.Stderr}
	var err error
	switch cmd {
	case "unpack":
		err = t.Unpack(arg(0), arg(1))
	case "build":
		err = t.Build(arg(0), out)
	case "init":
		err = t.Init(arg(0), arg(1))
	case "new":
		err = t.New(arg(0), arg(1), arg(2))
	case "roundtrip":
		err = t.Roundtrip(arg(0))
	case "help", "-h", "--help":
		fmt.Println(usage)
		return 0
	default:
		fmt.Println(usage)
		return 1
	}
	if errors.Is(err, xppc.ErrRoundtripDiffers) {
		return 1
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: "+err.Error())
		return 1
	}
	return 0
}
