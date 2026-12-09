package main

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/MihkelHunter/GOCompileXpp/internal/ax"
)

const axUsage = `xppc ax - import a project into an AX 2012 AOS and compile it (headless Ax32.exe autorun)

  xppc ax [projectDir] [flags]        build, import and compile a project (default: current folder)
  xppc ax -xpo file.xpo -element '\Classes\Foo'
  xppc ax -noimport -element '\Classes\Foo' -element '\Data Dictionary\Tables\Bar'

Flags:
  -note text       why this import (written to the import log)
  -xpo file        .xpo to import (default: the project's build output)
  -element path    AOT path to compile; repeat for more (default: the project's elements)
  -noimport        compile what is in the AOT, import nothing
  -config file     .axc client config (default: XPPC_AX_CONFIG). Use a DEV environment.
  -runner class    helper class in the AOT (default: XPPC_AX_RUNNER, else XppcCompileRunner)
  -logdir dir      import log folder (default: XPPC_AX_LOGDIR, else %USERPROFILE%\.xppc\ax-import-log)
  -ax32 file       Ax32.exe (default: XPPC_AX32, else the standard AX 2012 client path)
  -timeout secs    kill Ax32 after this long (default 900)
  -raw             print the full AX logs

Exit code: 0 clean, 1 compile errors, 2 the helper class did not run,
3 bad arguments or setup (no config, Ax32.exe or .xpo, or the project did not build): AX was not started.
Every run adds a row to <logdir>\imports.csv and keeps the exact .xpo imported in <logdir>\runs\.
First time: install the helper class with  xppc ax <GOCompileXpp>\ax-runner -note "install helper"`

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ", ") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// runAx runs xppc ax and returns its exit code.
func runAx(args []string, stdout, stderr io.Writer) int {
	o, help, err := parseAxArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, "error: "+err.Error())
		io.WriteString(stderr, axUsage+"\n")
		return ax.ExitSetup
	}
	if help {
		io.WriteString(stdout, axUsage+"\n")
		return ax.ExitOK
	}
	o.Out, o.Err = stdout, stderr
	code, err := ax.Run(o)
	if err != nil {
		fmt.Fprintln(stderr, "error: "+err.Error())
	}
	return code
}

// parseAxArgs reads the xppc ax arguments. Flags may come before or after the project folder.
func parseAxArgs(args []string) (o ax.Options, help bool, err error) {
	var elements multiFlag
	var timeout int
	fs := flag.NewFlagSet("ax", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.Note, "note", "", "")
	fs.StringVar(&o.Xpo, "xpo", "", "")
	fs.Var(&elements, "element", "")
	fs.BoolVar(&o.NoImport, "noimport", false, "")
	fs.StringVar(&o.Config, "config", "", "")
	fs.StringVar(&o.Runner, "runner", "", "")
	fs.StringVar(&o.LogDir, "logdir", "", "")
	fs.StringVar(&o.Ax32, "ax32", "", "")
	fs.IntVar(&timeout, "timeout", 900, "")
	fs.BoolVar(&o.Raw, "raw", false, "")
	fs.BoolVar(&help, "help", false, "")
	fs.BoolVar(&help, "h", false, "")

	var positional []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			return o, false, err
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	if help {
		return o, true, nil
	}
	if len(positional) > 1 {
		return o, false, fmt.Errorf("one project folder expected, got %s", strings.Join(positional, " "))
	}
	if timeout <= 0 {
		return o, false, fmt.Errorf("-timeout must be a positive number of seconds, got %d", timeout)
	}
	if len(positional) == 1 {
		o.ProjectDir = positional[0]
	}
	o.Elements = elements
	o.Timeout = time.Duration(timeout) * time.Second
	return o, false, nil
}
