package engine

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"postgo/internal/model"
)

func TestDigestMD5KnownVector(t *testing.T) {
	challenge := chooseDigest([]string{
		`Basic realm="legacy", Digest realm="testrealm@host.com", qop="auth, auth-int", nonce="dcd98b7102dd2f0e8b11d0f600bfb0c093"`,
	})
	if challenge == nil {
		t.Fatal("missing digest challenge")
	}
	header := challenge.header("GET", "/dir/index.html", "Mufasa", "Circle Of Life", "0a4f113b")
	if !strings.Contains(header, `response="6629fae49393a05397450978507c4ef1"`) {
		t.Fatalf("digest response = %s", header)
	}
}

func TestDigestReplaysBodyAndScopesCredentialsToOriginalOrigin(t *testing.T) {
	const body = "payload"
	const challenge = `Digest realm="test, API", nonce="abc", algorithm=SHA-256, qop="auth"`
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("Digest auth reached another origin")
		}
		w.Header().Set("WWW-Authenticate", challenge)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ := io.ReadAll(r.Body)
		if string(got) != body {
			t.Error("Digest changed the replayed body")
		}
		if r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", challenge)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.Header.Get("Authorization"), `uri="/upload?q=1"`) {
			t.Error("Digest ignored the effective request target")
		}
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer source.Close()
	request := model.Request{Method: "POST", URL: source.URL + "/upload?q=1",
		Body: model.Body{Type: "raw", Raw: body}, Auth: model.Auth{Type: "digest", Username: "user", Password: "fixture"}}
	response, err := Send(t.Context(), request, defaultOptions())
	if err != nil || response.Status != http.StatusUnauthorized || response.URL != target.URL || len(response.Redirects) != 1 {
		t.Fatalf("Digest flow = %+v, err = %v", response, err)
	}
}

func FuzzDigestChallengeParsing(f *testing.F) {
	f.Add(`Digest	realm="api,realm", nonce="n1", algorithm=SHA-256, qop="auth"`)
	f.Add(`Basic realm="x", Digest realm="y", nonce="n2", algorithm=MD5, Digest realm="z", nonce="n3", algorithm=SHA-512-256`)
	f.Fuzz(func(t *testing.T, header string) {
		c := chooseDigest([]string{header})
		if c != nil {
			h := c.header("GET", "/test", "u", "p", "cnonce")
			if !strings.HasPrefix(h, "Digest ") {
				t.Fatalf("invalid digest header: %q", h)
			}
		}
	})
}
