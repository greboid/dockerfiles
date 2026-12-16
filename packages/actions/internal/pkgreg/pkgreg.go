// Package pkgreg uploads files to the Forgejo package registries. It
// uploads before it deletes, so a failed upload leaves a published file
// in place.
package pkgreg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
	"git.mouse-lake.ts.net/packages/actions/internal/oidc"
)

const attempts = 4

// Client talks to the registries of one Forgejo instance.
type Client struct {
	http  *http.Client
	auth  string
	log   *slog.Logger
	delay time.Duration // before the first retry, doubling after that
}

// StatusError is an unexpected HTTP answer.
type StatusError struct {
	Op     string
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	msg := fmt.Sprintf("%s: %d %s", e.Op, e.Status, http.StatusText(e.Status))
	if body := strings.TrimSpace(e.Body); body != "" {
		msg += ": " + body
	}
	return msg
}

// IsConflict reports whether err means the file already exists.
func IsConflict(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Status == http.StatusConflict
}

// New returns a client authenticated with token, else an ID token minted
// for audience, else the job token.
func New(ctx context.Context, c *gha.Context, log *slog.Logger, token, audience string) (*Client, error) {
	auth := ""
	switch {
	case token != "":
		gha.Mask(token)
		auth = "token " + token
	case audience != "":
		jwt, err := oidc.Token(ctx, log, c.IDTokenURL, c.IDTokenToken, audience)
		if err != nil {
			return nil, err
		}
		gha.Mask(jwt)
		auth = "Bearer " + jwt
	case c.Token != "":
		gha.Mask(c.Token)
		auth = "token " + c.Token
	default:
		return nil, fmt.Errorf("no token; set the token or audience input (or provide GITHUB_TOKEN/GITEA_TOKEN)")
	}
	return &Client{http: &http.Client{Timeout: 30 * time.Minute}, auth: auth, log: log, delay: 2 * time.Second}, nil
}

// Upload puts the file at path to url. An existing file is a conflict
// (see IsConflict).
func (c *Client) Upload(ctx context.Context, url, path string) error {
	return c.send(ctx, http.MethodPut, url, path, http.StatusCreated)
}

// Replace puts the file at path to uploadURL and, when it already exists
// there, deletes fileURL and uploads again.
func (c *Client) Replace(ctx context.Context, uploadURL, fileURL, path string) error {
	err := c.Upload(ctx, uploadURL, path)
	if !IsConflict(err) {
		return err
	}
	c.log.Info("replacing " + fileURL)
	if err := c.Delete(ctx, fileURL); err != nil {
		return err
	}
	if err := c.Upload(ctx, uploadURL, path); err != nil {
		return fmt.Errorf("the previous file was deleted but its replacement failed: %w", err)
	}
	return nil
}

// Delete removes the file at url; a file that is already gone is not an error.
func (c *Client) Delete(ctx context.Context, url string) error {
	return c.send(ctx, http.MethodDelete, url, "", http.StatusNoContent, http.StatusOK, http.StatusNotFound)
}

// Get returns the body at url.
func (c *Client) Get(ctx context.Context, url string) ([]byte, error) {
	var body []byte
	err := c.retry(ctx, func() error {
		resp, err := c.do(ctx, http.MethodGet, url, "")
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return statusError(http.MethodGet+" "+url, resp)
		}
		body, err = io.ReadAll(resp.Body)
		return err
	})
	return body, err
}

// Post sends an empty POST, accepting the given statuses.
func (c *Client) Post(ctx context.Context, url string, accept ...int) error {
	return c.send(ctx, http.MethodPost, url, "", accept...)
}

// Same reports whether the file published at url matches the one at path.
func (c *Client) Same(ctx context.Context, url, path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	local, err := hash(f)
	if err != nil {
		return false, err
	}
	remote := ""
	err = c.retry(ctx, func() error {
		resp, err := c.do(ctx, http.MethodGet, url, "")
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return statusError(http.MethodGet+" "+url, resp)
		}
		remote, err = hash(resp.Body)
		return err
	})
	return local == remote, err
}

// Verify fails unless the file published at url matches the one at path.
func (c *Client) Verify(ctx context.Context, url, path string) error {
	same, err := c.Same(ctx, url, path)
	if err != nil {
		return err
	}
	if !same {
		return fmt.Errorf("%s does not match the uploaded file", url)
	}
	return nil
}

func (c *Client) send(ctx context.Context, method, url, path string, accept ...int) error {
	return c.retry(ctx, func() error {
		resp, err := c.do(ctx, method, url, path)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if slices.Contains(accept, resp.StatusCode) {
			return nil
		}
		return statusError(method+" "+url, resp)
	})
}

func (c *Client) do(ctx context.Context, method, url, path string) (*http.Response, error) {
	var body io.Reader
	size := int64(0)
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return nil, err
		}
		body, size = f, info.Size()
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	if path != "" {
		req.ContentLength = size
		req.Header.Set("Content-Type", "application/octet-stream")
		// Rejections arrive before the body is sent, not as a broken pipe.
		req.Header.Set("Expect", "100-continue")
	}
	req.Header.Set("Authorization", c.auth)
	return c.http.Do(req)
}

// retry repeats fn on network errors and server-side failures.
func (c *Client) retry(ctx context.Context, fn func() error) error {
	delay := c.delay
	for attempt := 1; ; attempt++ {
		err := fn()
		var se *StatusError
		var pe *os.PathError
		if err == nil || attempt == attempts || errors.As(err, &pe) ||
			errors.As(err, &se) && se.Status < 500 && se.Status != http.StatusTooManyRequests {
			return err
		}
		c.log.Warn(fmt.Sprintf("%v; retrying in %s", err, delay))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay *= 2
	}
}

func statusError(op string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	return &StatusError{Op: op, Status: resp.StatusCode, Body: string(body)}
}

func hash(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
