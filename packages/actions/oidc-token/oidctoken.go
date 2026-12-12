// Package oidctoken fetches an ID token for a Forgejo Authorized
// Integration and hands it to later steps as a masked output, for
// calls no other action covers.
package oidctoken

import (
	"context"
	"fmt"
	"log/slog"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
	"git.mouse-lake.ts.net/packages/actions/internal/oidc"
)

// Run fetches a token minted for audience and sets the token output.
func Run(ctx context.Context, c *gha.Context, log *slog.Logger, audience string) error {
	if audience == "" {
		return fmt.Errorf("audience input is required")
	}
	jwt, err := oidc.Token(ctx, log, c.IDTokenURL, c.IDTokenToken, audience)
	if err != nil {
		return err
	}
	c.Mask(jwt)
	if err := c.Output("token", jwt); err != nil {
		return err
	}
	log.Info("fetched an ID token for audience " + audience)
	return nil
}
