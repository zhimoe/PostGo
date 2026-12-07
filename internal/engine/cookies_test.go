package engine

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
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

func FuzzOriginAndCookieRedirectPolicy(f *testing.F) {
	f.Add("http", "example.com", "80", "https", "example.com", "443")
	f.Add("https", "example.com", "443", "http", "example.com", "80")
	f.Add("http", "example.com", "8080", "https", "example.com", "8443")
	f.Add("https", "a.example.com", "", "https", "b.example.com", "")
	f.Fuzz(func(t *testing.T, s1, h1, p1, s2, h2, p2 string) {
		if h1 == "" || h2 == "" || strings.ContainsAny(h1+h2+p1+p2, "/?#@ ") {
			return
		}
		u1, err1 := url.Parse(s1 + "://" + h1 + func() string { if p1 != "" { return ":" + p1 }; return "" }())
		u2, err2 := url.Parse(s2 + "://" + h2 + func() string { if p2 != "" { return ":" + p2 }; return "" }())
		if err1 != nil || err2 != nil {
			return
		}
		same := sameOrigin(u1, u2)
		cookieOK := cookieRedirectAllowed(u1, u2)
		if same && !cookieOK {
			t.Fatalf("sameOrigin(%v, %v) was true but cookieRedirectAllowed was false", u1, u2)
		}
		if strings.EqualFold(u1.Scheme, "https") && strings.EqualFold(u2.Scheme, "http") && cookieOK {
			t.Fatalf("cookieRedirectAllowed permitted HTTPS->HTTP downgrade: %v -> %v", u1, u2)
		}
	})
}

func TestCookieJarEditCaseInsensitiveAndSaveRollback(t *testing.T) {
	saves := 0
	failSave := false
	jar := NewPersistentJar(nil, func(records []model.StoredCookie) error {
		saves++
		if failSave {
			return errors.New("disk full")
		}
		return nil
	})
	u, _ := url.Parse("https://Example.COM/app")
	// Deleting a non-existent cookie should not trigger save.
	jar.SetCookies(u, []*http.Cookie{{Name: "ghost", Value: "x", MaxAge: -1}})
	if saves != 0 {
		t.Fatalf("deleting absent cookie triggered %d saves", saves)
	}
	// Normal set persists.
	jar.SetCookies(u, []*http.Cookie{{Name: "sid", Value: "1"}})
	if saves != 1 || len(jar.Entries()) != 1 {
		t.Fatalf("set cookie saves=%d entries=%d", saves, len(jar.Entries()))
	}
	// Failed save keeps memory intact.
	failSave = true
	jar.SetCookies(u, []*http.Cookie{{Name: "sid", Value: "2"}})
	if got := jar.Entries(); len(got) != 1 || got[0].Value != "1" {
		t.Fatalf("failed save mutated in-memory cookie: %+v", got)
	}
	// Case-insensitive Edit succeeds.
	failSave = false
	v := "updated"
	if err := jar.Edit("EXAMPLE.COM", "/", "sid", &v); err != nil {
		t.Fatalf("case-insensitive Edit failed: %v", err)
	}
	if got := jar.Entries(); len(got) != 1 || got[0].Value != "updated" {
		t.Fatalf("updated cookie = %+v", got)
	}
}
