package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
	"git.mouse-lake.ts.net/packages/actions/oidc-token"
)

var (
	audience = flag.String("audience", "", "Audience of a Forgejo Authorized Integration")
	debug    = flag.Bool("debug", false, "Enable debug logging")
)

func main() {
	flag.Parse()

	c := gha.ContextFromEnv()
	log := gha.ConfigureLogging("oidc-token", *debug)

	if err := oidctoken.Run(context.Background(), c, log, *audience); err != nil {
		fmt.Fprintf(os.Stderr, "[oidc-token] ERROR: %v\n", err)
		os.Exit(1)
	}
}
