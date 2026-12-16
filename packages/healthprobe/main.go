package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"
)

var (
	timeout  = flag.Duration("timeout", 5*time.Second, "How long each probe may take.")
	insecure = flag.Bool("insecure", false, "Do not verify TLS certificates for https targets.")
)

func main() {
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [options] target...\n\nTargets are http://, https:// or tcp:// URLs.\n\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}

	status := 0
	for _, target := range flag.Args() {
		if err := probe(target, *timeout, *insecure); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", target, err)
			status = 1
		}
	}
	os.Exit(status)
}

func probe(target string, timeout time.Duration, insecure bool) error {
	u, err := url.Parse(target)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	switch u.Scheme {
	case "http", "https":
		return probeHTTP(ctx, u, insecure)
	case "tcp":
		return probeTCP(ctx, u)
	default:
		return fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
}

func probeHTTP(ctx context.Context, u *url.URL, insecure bool) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           nil,
			TLSClientConfig: &tls.Config{InsecureSkipVerify: insecure},
		},
		// A redirect is a response from the service itself; following it could
		// make the probe depend on another host.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 400 {
		return fmt.Errorf("status %s", res.Status)
	}
	return nil
}

func probeTCP(ctx context.Context, u *url.URL) error {
	if u.Port() == "" {
		return errors.New("no port given")
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", u.Host)
	if err != nil {
		return err
	}
	return conn.Close()
}
