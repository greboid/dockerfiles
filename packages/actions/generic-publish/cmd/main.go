package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"git.mouse-lake.ts.net/packages/actions/generic-publish"
	"git.mouse-lake.ts.net/packages/actions/internal/gha"
)

var (
	pkg        = flag.String("package", "", "Package name")
	version    = flag.String("version", "", "Package version")
	files      = flag.String("files", "", "Whitespace-separated files to upload, each as path or name=path")
	owner      = flag.String("owner", "", "Owner of the package; defaults to the workflow's repository owner")
	onConflict = flag.String("on-conflict", "error", "When a file already exists: error, replace or revision")
	audience   = flag.String("audience", "", "Audience of a Forgejo Authorized Integration")
	debug      = flag.Bool("debug", false, "Enable debug logging")
)

func main() {
	flag.Parse()

	c := gha.ContextFromEnv()
	log := gha.ConfigureLogging("generic-publish", *debug)

	in := genericpublish.Inputs{
		Package:    *pkg,
		Version:    *version,
		Files:      *files,
		Owner:      *owner,
		OnConflict: *onConflict,
		Token:      os.Getenv("TOKEN"),
		Audience:   *audience,
	}
	if err := genericpublish.Run(context.Background(), c, log, in); err != nil {
		fmt.Fprintf(os.Stderr, "[generic-publish] ERROR: %v\n", err)
		os.Exit(1)
	}
}
