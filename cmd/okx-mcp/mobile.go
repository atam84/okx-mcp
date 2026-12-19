package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"okx-mcp/internal/mcpserver"
	"okx-mcp/internal/okx"
)

func mobileSecret(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 66 {
		return "", fmt.Errorf("expected a private regular token file (0600)")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func runMobile(args []string) error {
	fs := flag.NewFlagSet("mobile", flag.ContinueOnError)
	address := fs.String("listen", "", "explicit private IP:port")
	cert := fs.String("cert", "", "TLS certificate chain (PEM)")
	key := fs.String("key", "", "TLS private key (PEM)")
	tokenFile := fs.String("token-file", "", "private file containing a random 64-character hex bearer token")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *address == "" || *cert == "" || *key == "" || *tokenFile == "" {
		return fmt.Errorf("mobile requires -listen, -cert, -key and -token-file")
	}
	token, err := mobileSecret(*tokenFile)
	if err != nil {
		return err
	}
	ex, err := okx.NewProductionClient(okx.Options{})
	if err != nil {
		return err
	}
	h, err := mcpserver.MobileHandler(ex, version, *address, token)
	if err != nil {
		return err
	}
	pair, err := tls.LoadX509KeyPair(*cert, *key)
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(*address)
	if err != nil || leaf.VerifyHostname(host) != nil || time.Now().Before(leaf.NotBefore) || time.Now().After(leaf.NotAfter) {
		return fmt.Errorf("expected current certificate valid for the listening IP")
	}
	srv := &http.Server{Addr: *address, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}}}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServeTLS("", "") }()
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}
