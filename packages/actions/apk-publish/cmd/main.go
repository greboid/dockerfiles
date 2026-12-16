package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"git.mouse-lake.ts.net/packages/actions/apk-publish"
	"git.mouse-lake.ts.net/packages/actions/internal/gha"
)

var (
	files      = flag.String("files", "", "Whitespace-separated apk paths or globs; defaults to dist/*/*.apk")
	repository = flag.String("repository", "", "Registry URL to publish to; defaults to the one the recipe lists")
	recipe     = flag.String("recipe", "", "melange recipe to read the registry URL from; defaults to melange.yaml")
	publish    = flag.String("publish", "true", "Publish the files; false only resolves the registry URL")
	link       = flag.String("link", "true", "Link the packages to the workflow's repository")
	audience   = flag.String("audience", "", "Audience of a Forgejo Authorized Integration")
	keep       = flag.String("keep", "", "Versions of each published package to keep in the repository, the published one included; empty or 0 keeps all")
	debug      = flag.Bool("debug", false, "Enable debug logging")
)

func main() {
	flag.Parse()

	c := gha.ContextFromEnv()
	log := gha.ConfigureLogging("apk-publish", *debug)

	in := apkpublish.Inputs{
		Files:      *files,
		Repository: *repository,
		Recipe:     *recipe,
		Publish:    *publish,
		Link:       *link,
		Token:      os.Getenv("TOKEN"),
		Audience:   *audience,
		Keep:       *keep,
	}
	if err := apkpublish.Run(context.Background(), c, log, in); err != nil {
		fmt.Fprintf(os.Stderr, "[apk-publish] ERROR: %v\n", err)
		os.Exit(1)
	}
}
