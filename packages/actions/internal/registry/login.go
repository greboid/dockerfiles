// Package registry verifies registry credentials over the Registry
// HTTP API v2 and stores them in a docker config.json, the authfile
// format buildah, skopeo, apko and the docker CLI all read.
package registry

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrUnauthorized is returned by Verify when the registry rejects the
// credentials.
var ErrUnauthorized = errors.New("invalid credentials")

// Client is used for all registry requests.
var Client = &http.Client{Timeout: 30 * time.Second}

const userAgent = "forgejo-pure-actions/1.0 (+go)"

// Normalize strips any scheme and path from a registry address,
// mapping empty input to docker.io.
func Normalize(reg string) string {
	if i := strings.Index(reg, "://"); i >= 0 {
		reg = reg[i+3:]
	}
	if i := strings.IndexByte(reg, '/'); i >= 0 {
		reg = reg[:i]
	}
	if reg == "" {
		return "docker.io"
	}
	return reg
}

// IsDockerHub reports whether reg names Docker Hub.
func IsDockerHub(reg string) bool {
	switch Normalize(reg) {
	case "docker.io", "registry-1.docker.io", "index.docker.io":
		return true
	}
	return false
}

// apiHost returns the host serving the v2 API for reg.
func apiHost(reg string) string {
	if IsDockerHub(reg) {
		return "registry-1.docker.io"
	}
	return Normalize(reg)
}

// authKey returns the config.json auths key for reg. Docker Hub uses
// the legacy key, which both the docker CLI and containers/image read.
func authKey(reg string) string {
	if IsDockerHub(reg) {
		return "https://index.docker.io/v1/"
	}
	return Normalize(reg)
}

// Login verifies the credentials against reg and stores them in
// authfile.
func Login(ctx context.Context, authfile, reg, username, password string) error {
	if err := Verify(ctx, Client, reg, username, password); err != nil {
		return err
	}
	return Store(authfile, reg, username, password)
}

// Verify pings the registry's /v2/ endpoint and answers its auth
// challenge (Basic, or a Bearer token request) with the credentials.
func Verify(ctx context.Context, client *http.Client, reg, username, password string) error {
	ping := "https://" + apiHost(reg) + "/v2/"

	resp, err := get(ctx, client, ping, nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("GET %s: unexpected status %s", ping, resp.Status)
	}

	scheme, params := parseChallenge(resp.Header.Get("WWW-Authenticate"))
	var authz string
	switch scheme {
	case "basic":
		authz = "Basic " + basic(username, password)
	case "bearer":
		token, err := bearerToken(ctx, client, params, username, password)
		if err != nil {
			return err
		}
		authz = "Bearer " + token
	default:
		return fmt.Errorf("GET %s: unsupported auth challenge %q", ping, resp.Header.Get("WWW-Authenticate"))
	}

	resp, err = get(ctx, client, ping, map[string]string{"Authorization": authz})
	if err != nil {
		return err
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrUnauthorized
	}
	return fmt.Errorf("GET %s: unexpected status %s", ping, resp.Status)
}

// bearerToken requests a token from the challenge's realm using basic
// auth.
func bearerToken(ctx context.Context, client *http.Client, params map[string]string, username, password string) (string, error) {
	realm := params["realm"]
	if realm == "" {
		return "", fmt.Errorf("bearer challenge has no realm")
	}
	u, err := url.Parse(realm)
	if err != nil {
		return "", fmt.Errorf("bearer realm %q: %w", realm, err)
	}
	q := u.Query()
	if s := params["service"]; s != "" {
		q.Set("service", s)
	}
	if s := params["scope"]; s != "" {
		q.Set("scope", s)
	}
	u.RawQuery = q.Encode()

	resp, err := get(ctx, client, u.String(), map[string]string{"Authorization": "Basic " + basic(username, password)})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", ErrUnauthorized
	default:
		return "", fmt.Errorf("token request to %s: unexpected status %s", u.Host, resp.Status)
	}
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("token response from %s: %w", u.Host, err)
	}
	if body.Token != "" {
		return body.Token, nil
	}
	if body.AccessToken != "" {
		return body.AccessToken, nil
	}
	return "", fmt.Errorf("token response from %s contained no token", u.Host)
}

func get(ctx context.Context, client *http.Client, u string, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return client.Do(req)
}

func basic(username, password string) string {
	return base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
}

// parseChallenge splits a WWW-Authenticate header into its lowercased
// scheme and parameters.
func parseChallenge(h string) (string, map[string]string) {
	scheme, rest, _ := strings.Cut(strings.TrimSpace(h), " ")
	params := map[string]string{}
	for rest != "" {
		rest = strings.TrimLeft(rest, " ,")
		key, after, ok := strings.Cut(rest, "=")
		if !ok {
			break
		}
		key = strings.ToLower(strings.TrimSpace(key))
		var val string
		if strings.HasPrefix(after, `"`) {
			// Quoted value: may contain commas (e.g. multiple scopes).
			after = after[1:]
			var b strings.Builder
			i := 0
			for ; i < len(after) && after[i] != '"'; i++ {
				if after[i] == '\\' && i+1 < len(after) {
					i++
				}
				b.WriteByte(after[i])
			}
			val = b.String()
			if i < len(after) {
				i++
			}
			rest = after[i:]
		} else {
			val, rest, _ = strings.Cut(after, ",")
			val = strings.TrimSpace(val)
		}
		params[key] = val
	}
	return strings.ToLower(scheme), params
}

// Store merges the credentials into authfile, preserving any other
// entries and top-level fields.
func Store(authfile, reg, username, password string) error {
	config := map[string]json.RawMessage{}
	b, err := os.ReadFile(authfile)
	switch {
	case err == nil && len(strings.TrimSpace(string(b))) > 0:
		if err := json.Unmarshal(b, &config); err != nil {
			return fmt.Errorf("authfile %s is not valid JSON: %w", authfile, err)
		}
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return err
	}

	auths := map[string]json.RawMessage{}
	if raw, ok := config["auths"]; ok {
		if err := json.Unmarshal(raw, &auths); err != nil {
			return fmt.Errorf("authfile %s: auths is not an object: %w", authfile, err)
		}
	}
	entry, err := json.Marshal(map[string]string{"auth": basic(username, password)})
	if err != nil {
		return err
	}
	auths[authKey(reg)] = entry
	if config["auths"], err = json.Marshal(auths); err != nil {
		return err
	}

	out, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(authfile), 0o755); err != nil {
		return err
	}
	return os.WriteFile(authfile, append(out, '\n'), 0o600)
}
