package engine

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"postgo/internal/model"
)

func TestStreamingDownloadBypassesPreviewLimit(t *testing.T) {
	const size = MaxBody + 123
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		block := bytes.Repeat([]byte{0x91}, 64<<10)
		for remaining := size; remaining > 0; remaining -= len(block) {
			if _, err := w.Write(block[:min(remaining, len(block))]); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	options := defaultOptions()
	options.SaveResponse = func(reader io.Reader) (int64, error) { return io.Copy(io.Discard, reader) }
	got, err := Send(t.Context(), model.Request{URL: server.URL}, options)
	if err != nil || got.Size != size || got.Truncated || got.Body != "" || got.BodyBase64 != "" {
		t.Fatalf("streamed body data carried across preview bridge: %+v, %v", got, err)
	}
}

func TestSSEDeliversBeforeEOFAndSurvivesHeaderDeadline(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		_, _ = io.WriteString(w, "data: 第一条\n\n")
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Error(err)
			return
		}
		select {
		case <-release:
			_, _ = io.WriteString(w, "data: second\n\n")
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	options := defaultOptions()
	chunk := make(chan string, 10)
	options.EventStream = func(update model.StreamUpdate) error {
		if update.Chunk != "" {
			chunk <- update.Chunk
		}
		return nil
	}
	done := make(chan error, 1)
	go func() {
		response, err := Send(ctx, model.Request{URL: server.URL, Settings: model.RequestSettings{TimeoutMs: 500}}, options)
		if err == nil && response.Body != "data: 第一条\n\ndata: second\n\n" {
			err = errors.New("response lost an event")
		}
		done <- err
	}()
	select {
	case first := <-chunk:
		if !strings.Contains(first, "第一条") {
			t.Fatalf("first chunk = %q", first)
		}
	case err := <-done:
		t.Fatalf("send finished before first event: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-done:
		t.Fatalf("event stream ended while waiting for second event: %v", err)
	case <-time.After(550 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestTLSProfileAppliesOnlyToOriginalHTTPSOrigin(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(10), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	clientCert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pemString := func(kind string, raw []byte) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: raw}))
	}
	target := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.PeerCertificates) != 0 {
			t.Error("client certificate crossed origins")
		}
		_, _ = io.WriteString(w, "target")
	}))
	target.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
	target.StartTLS()
	defer target.Close()
	source := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, target.URL, http.StatusFound)
		} else {
			_, _ = io.WriteString(w, "authenticated")
		}
	}))
	clients := x509.NewCertPool()
	clients.AddCert(clientCert)
	source.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clients}
	source.StartTLS()
	defer source.Close()
	options := defaultOptions()
	profile := model.TLSProfile{Origin: source.URL, CA: pemString("CERTIFICATE", source.Certificate().Raw),
		ClientCertificate: pemString("CERTIFICATE", der), ClientKey: pemString("PRIVATE KEY", keyDER)}
	options.Settings.TLSProfiles = []model.TLSProfile{profile}
	if err := ValidateTLSProfiles(options.Settings.TLSProfiles); err != nil {
		t.Fatal(err)
	}
	response, err := Send(t.Context(), model.Request{URL: source.URL}, options)
	if err != nil || response.Body != "authenticated" {
		t.Fatalf("mTLS = %+v, err = %v", response, err)
	}
	options.Settings.VerifyTLS = false
	response, err = Send(t.Context(), model.Request{URL: source.URL + "/redirect"}, options)
	if err != nil || response.Body != "target" {
		t.Fatalf("redirect = %+v, err = %v", response, err)
	}
}

func FuzzEventStreamUTF8AndTruncation(f *testing.F) {
	f.Add([]byte("data: hello\n\n"))
	f.Add([]byte{0xff, 0xfe, '\n', 0x80, 'a'})
	f.Fuzz(func(t *testing.T, data []byte) {
		var emitted strings.Builder
		preview, total, truncated, err := readEventStream(bytes.NewReader(data), func(chunk string) error {
			emitted.WriteString(chunk)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if total != len(data) {
			t.Fatalf("total = %d, want %d", total, len(data))
		}
		if preview != emitted.String() {
			t.Fatal("preview diverged from emitted chunks")
		}
		if !utf8.ValidString(preview) {
			t.Fatal("preview is not valid UTF-8")
		}
		if len(preview) > maxEventPreview {
			t.Fatalf("preview exceeded cap: %d > %d", len(preview), maxEventPreview)
		}
		if len(data) <= maxEventPreview/3-utf8.UTFMax && truncated {
			t.Fatalf("short payload (%d bytes) falsely marked truncated", len(data))
		}
	})
}
