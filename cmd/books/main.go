package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/alecthomas/kong"

	"github.com/voska/openbooks/internal/cli"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/output"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	var root cli.Root
	root.Out = os.Stdout
	root.Err = os.Stderr
	root.Build = cli.BuildInfo{
		Version: version,
		Commit:  commit,
		Date:    date,
		Go:      runtime.Version(),
	}

	exited := false
	exitCode := 0
	parser, err := kong.New(
		&root,
		kong.Name("books"),
		kong.Description("OpenBooks — headless, self-hosted double-entry accounting for humans and AI agents."),
		kong.UsageOnError(),
		kong.Writers(os.Stdout, os.Stderr),
		kong.Exit(func(code int) {
			exited = true
			exitCode = code
		}),
	)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "internal cli error: %v\n", err)
		return int(errfmt.ExitGeneral)
	}

	kctx, err := parser.Parse(args)
	if exited {
		return exitCode
	}
	if err != nil {
		var parseErr *kong.ParseError
		if errors.As(err, &parseErr) {
			_, _ = fmt.Fprintf(os.Stderr, "error: %v\n", parseErr)
			return int(errfmt.ExitUsage)
		}
		_, _ = fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return int(errfmt.ExitUsage)
	}

	if err := kctx.Run(&root.Globals); err != nil {
		emitError(&root.Globals, kctx.Command(), err)
		return int(errfmt.CodeOf(err))
	}
	return int(errfmt.ExitOK)
}

func emitError(g *cli.Globals, command string, err error) {
	if g.JSON {
		var coded *errfmt.CodedError
		errObj := map[string]any{
			"exit_code": errfmt.CodeOf(err),
			"code":      "error",
			"message":   err.Error(),
		}
		if errors.As(err, &coded) {
			errObj["code"] = coded.Code
			errObj["message"] = coded.Detail
			if coded.Hint != "" {
				errObj["hint"] = coded.Hint
			}
		}
		env := output.Envelope{
			OK: false,
			Meta: output.Meta{
				Command:   command,
				Entity:    g.Entity,
				Timestamp: time.Now().UTC().Format(time.RFC3339),
			},
			Error: errObj,
		}
		enc := json.NewEncoder(g.Out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(env)
		return
	}
	_, _ = fmt.Fprintf(g.Err, "error: %v\n", err)
}
