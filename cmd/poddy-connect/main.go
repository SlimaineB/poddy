// Command poddy-connect is the ProxyCommand used by the Poddy desktop editor
// extension. It carries the SSH transport over a WebSocket to the portal.
package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

const (
	connectInitialBackoff    = 100 * time.Millisecond
	connectMaxBackoff        = 3 * time.Second
	connectBackoffResetAfter = 3 * time.Second
)

var errStopped = errors.New("stopped")

func main() {
	// Some antivirus web shields set SSLKEYLOGFILE to a named pipe to MITM TLS.
	// Clear it so the helper does not emit keylog warnings.
	os.Unsetenv("SSLKEYLOGFILE")
	log.SetFlags(0)
	log.SetPrefix("poddy-connect: ")
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run() error {
	portal := flag.String("portal", "", "portal URL, for example https://poddy.example.com")
	workspace := flag.String("workspace", "", "workspace name")
	ticket := flag.String("ticket", "", "desktop connection ticket")
	ticketFile := flag.String("ticket-file", "", "file containing the desktop connection ticket")
	ticketDir := flag.String("ticket-dir", "", "directory containing per-workspace desktop connection tickets")
	caFile := flag.String("ca-file", "", "additional CA bundle for a private portal certificate")
	insecure := flag.Bool("insecure", false, "disable portal TLS certificate verification")
	timeout := flag.Duration("timeout", 5*time.Second, "WebSocket handshake timeout")
	noReconnect := flag.Bool("no-reconnect", false, "exit on the first disconnection instead of retrying")
	flag.Parse()

	*workspace = strings.TrimPrefix(strings.TrimSpace(*workspace), "poddy-desktop-")
	if *workspace == "" {
		return errors.New("--workspace is required")
	}
	if strings.TrimSpace(*portal) == "" {
		return errors.New("--portal is required")
	}
	connectionTicket := strings.TrimSpace(*ticket)
	if connectionTicket == "" && strings.TrimSpace(*ticketFile) != "" {
		data, err := os.ReadFile(*ticketFile)
		if err != nil {
			return fmt.Errorf("read ticket file: %w", err)
		}
		connectionTicket = strings.TrimSpace(string(data))
	}
	if connectionTicket == "" && strings.TrimSpace(*ticketDir) != "" {
		data, err := os.ReadFile(filepath.Join(*ticketDir, *workspace+".ticket"))
		if err != nil {
			return fmt.Errorf("read ticket file: %w", err)
		}
		connectionTicket = strings.TrimSpace(string(data))
	}
	if connectionTicket == "" {
		return errors.New("--ticket, --ticket-file, or --ticket-dir is required")
	}
	target, err := sshURL(*portal, *workspace, connectionTicket)
	if err != nil {
		return err
	}

	tlsConfig, err := portalTLSConfig(*caFile, *insecure)
	if err != nil {
		return err
	}
	dialer := websocket.Dialer{
		HandshakeTimeout: *timeout,
		Proxy:            http.ProxyFromEnvironment,
		TLSClientConfig:  tlsConfig,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)

	backoff := connectInitialBackoff
	lastSuccess := time.Time{}
	for {
		ws, resp, err := dialer.Dial(target.String(), nil)
		if err != nil {
			if resp != nil {
				log.Printf("portal returned %s: %v", resp.Status, err)
			} else {
				log.Printf("connect %s: %v", target, err)
			}
			if *noReconnect {
				return fmt.Errorf("connect %s: %w", target, err)
			}
			var stopped bool
			backoff, stopped = waitRetry(stop, backoff, &lastSuccess)
			if stopped {
				return nil
			}
			continue
		}

		err = serveWebSocket(ws, stop)
		_ = ws.Close()
		if err != nil && !errors.Is(err, errStopped) {
			log.Printf("tunnel closed: %v", err)
		}
		if err == nil {
			lastSuccess = time.Now()
		}
		if *noReconnect || errors.Is(err, errStopped) {
			if err == nil {
				return nil
			}
			return err
		}
		var stopped bool
		backoff, stopped = waitRetry(stop, backoff, &lastSuccess)
		if stopped {
			return nil
		}
	}
}

func serveWebSocket(ws *websocket.Conn, stop <-chan os.Signal) error {
	ws.SetReadLimit(1 << 20)

	done := make(chan error, 2)
	go func() {
		done <- copyWebSocketToStdout(ws)
	}()
	go func() {
		done <- copyStdinToWebSocket(ws)
	}()

	select {
	case err := <-done:
		if err == nil || isExpectedClose(err) {
			return nil
		}
		return err
	case <-stop:
		_ = ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		return errStopped
	}
}

func waitBackoff(stop <-chan os.Signal, backoff time.Duration) error {
	delay := backoff + connectJitter(backoff)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-stop:
		return errStopped
	}
}

// waitRetry pauses once for the current backoff (plus jitter) and returns the
// next backoff. It resets the backoff to its initial value when the last
// successful connection is older than connectBackoffResetAfter. The boolean is
// true when the caller should stop because a signal was received.
func waitRetry(stop <-chan os.Signal, backoff time.Duration, lastSuccess *time.Time) (time.Duration, bool) {
	if !lastSuccess.IsZero() && time.Since(*lastSuccess) > connectBackoffResetAfter {
		backoff = connectInitialBackoff
		*lastSuccess = time.Time{}
	}
	next := nextConnectBackoff(backoff)
	if err := waitBackoff(stop, backoff); err != nil {
		return next, true
	}
	return next, false
}

func nextConnectBackoff(current time.Duration) time.Duration {
	if current <= 0 {
		return connectInitialBackoff
	}
	next := current * 2
	if next > connectMaxBackoff {
		return connectMaxBackoff
	}
	return next
}

func connectJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return time.Duration(rand.Int64N(int64(d/2) + 1))
}

func sshURL(portal, workspace, ticket string) (*url.URL, error) {
	target, err := url.Parse(strings.TrimSpace(portal))
	if err != nil {
		return nil, fmt.Errorf("invalid portal URL: %w", err)
	}
	switch target.Scheme {
	case "http":
		target.Scheme = "ws"
	case "https":
		target.Scheme = "wss"
	case "ws", "wss":
	default:
		return nil, fmt.Errorf("unsupported portal scheme %q", target.Scheme)
	}
	target.Path = "/api/desktop/ssh"
	target.RawPath = ""
	target.RawQuery = ""
	target.Fragment = ""
	query := target.Query()
	query.Set("workspace", workspace)
	query.Set("ticket", ticket)
	target.RawQuery = query.Encode()
	return target, nil
}

func portalTLSConfig(caFile string, insecure bool) (*tls.Config, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if insecure {
		config.InsecureSkipVerify = true
	}
	if strings.TrimSpace(caFile) == "" {
		return config, nil
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("read CA file: %w", err)
	}
	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		roots = x509.NewCertPool()
	}
	if !roots.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("CA file %q contains no certificates", caFile)
	}
	config.RootCAs = roots
	return config, nil
}

func copyWebSocketToStdout(ws *websocket.Conn) error {
	for {
		_, reader, err := ws.NextReader()
		if err != nil {
			return err
		}
		if _, err := io.Copy(os.Stdout, reader); err != nil {
			return err
		}
	}
}

func copyStdinToWebSocket(ws *websocket.Conn) error {
	buf := make([]byte, 32<<10)
	for {
		n, err := os.Stdin.Read(buf)
		if n > 0 {
			if writeErr := ws.WriteMessage(websocket.BinaryMessage, buf[:n]); writeErr != nil {
				return writeErr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				_ = ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
				return nil
			}
			return err
		}
	}
}

func isExpectedClose(err error) bool {
	return websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseNoStatusReceived)
}
