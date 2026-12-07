package engine

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"postgo/internal/model"
)

func FuzzPersistentJarMatchesStandard(f *testing.F) {
	f.Add("example.com", "api.example.com", "/api/auth", "/api/user", ".example.com", "/", false, 0)
	f.Add("example.com", "other.com", "/", "/", ".com", "", true, 1)
	f.Add("localhost", "localhost", "/子/路径", "/子/item", "", "/子", false, 10)
	f.Fuzz(func(t *testing.T, source, target, fromPath, toPath, domain, cookiePath string, secure bool, maxAge int) {
		if len(source)+len(target)+len(fromPath)+len(toPath)+len(domain)+len(cookiePath) > 500 ||
			maxAge < -10 || maxAge > 1_000_000 {
			t.Skip()
		}
		origin, err := url.Parse("https://" + source)
		if err != nil || origin.Hostname() == "" || origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
			t.Skip()
		}
		dest, err := url.Parse("http://" + target)
		if err != nil || dest.Hostname() == "" || dest.User != nil || dest.Path != "" || dest.RawQuery != "" || dest.Fragment != "" {
			t.Skip()
		}
		origin.Path, dest.Path = fromPath, toPath
		cookie := &http.Cookie{Name: "session", Value: "fixture", Path: cookiePath, Domain: domain, Secure: secure, MaxAge: maxAge}
		if cookie.Valid() != nil {
			t.Skip()
		}
		baseline := standardJar()
		baseline.SetCookies(origin, []*http.Cookie{cookie})
		custom := NewJar()
		custom.SetCookies(origin, []*http.Cookie{cookie})
		reopened := NewPersistentJar(custom.Entries(), nil)
		for _, scheme := range []string{"http", "https"} {
			dest.Scheme = scheme
			want := len(baseline.Cookies(dest))
			if got := len(custom.Cookies(dest)); got != want || len(reopened.Cookies(dest)) != want ||
				len(reopened.Matching(dest)) != want {
				t.Fatalf("cookie applicability changed after saving or reopening (%s to %s): live=%d persisted=%d want=%d", origin, dest, got, len(reopened.Cookies(dest)), want)
			}
		}
	})
}

func TestMatchingExposesDistinctPathsForIdenticalCookies(t *testing.T) {
	u, err := url.Parse("https://example.test/private/user")
	if err != nil {
		t.Fatal(err)
	}
	jar := NewJar()
	jar.SetCookies(u, []*http.Cookie{
		{Name: "session", Value: "same", Path: "/"},
		{Name: "session", Value: "same", Path: "/private", HttpOnly: true, Secure: true},
	})
	rows := jar.Matching(u)
	if len(rows) != 2 || rows[0].Path != "/private" || rows[1].Path != "/" ||
		!rows[0].HTTPOnly || !rows[0].Secure || rows[0].Domain != "example.test" {
		t.Fatalf("Cookie metadata = %+v", rows)
	}
}

func TestUpgradeSendsJarCookieAndStillStripsAuth(t *testing.T) {
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("authorization forwarded to different origin")
		}
		_, _ = io.WriteString(w, r.Header.Get("Cookie"))
	}))
	defer tlsServer.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "login", Value: "fixture", Path: "/"})
		http.Redirect(w, r, tlsServer.URL, http.StatusFound)
	}))
	defer origin.Close()
	opts := defaultOptions()
	opts.Settings.VerifyTLS = false
	resp, err := Send(t.Context(), model.Request{URL: origin.URL, Auth: model.Auth{Type: "bearer", Token: "fixture"}}, opts)
	if err != nil || resp.Body != "login=fixture" {
		t.Fatalf("upgrade: response=%+v error=%v", resp, err)
	}
}

func TestRedirectLimitPreservesResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := http.StatusFound
		if r.Header.Get("X-Redirect") != "" {
			code = http.StatusTemporaryRedirect
		}
		w.Header().Set("Location", fmt.Sprintf("/next?q=%s", r.URL.Query().Get("q")+"x"))
		w.WriteHeader(code)
		_, _ = io.WriteString(w, "last response")
	}))
	defer srv.Close()
	for _, redirectHeader := range []string{"", "true"} {
		resp, err := Send(t.Context(), model.Request{URL: srv.URL, Headers: []model.KV{
			{Key: "X-Redirect", Value: redirectHeader, Enabled: true},
		}}, defaultOptions())
		if err != nil || resp.Body != "last response" || len(resp.Redirects) != 9 ||
			!slices.Contains(resp.Warnings, "已达重定向上限，显示最后一跳响应") {
			t.Fatalf("redirect limit: response=%+v error=%v", resp, err)
		}
	}
}
