package engine

import (
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"postgo/internal/model"
)

// CookieJar keeps an ordered record of accepted cookies for persistence and editing.
// The standard jar decides which cookies to send.
type CookieJar struct {
	mu      sync.Mutex
	jar     *cookiejar.Jar
	records []model.StoredCookie
	save    func([]model.StoredCookie) error
}

func standardJar() *cookiejar.Jar {
	jar, _ := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	return jar
}

func NewJar() *CookieJar { return NewPersistentJar(nil, nil) }

func NewPersistentJar(records []model.StoredCookie, save func([]model.StoredCookie) error) *CookieJar {
	j := &CookieJar{save: save}
	j.Replace(records)
	return j
}

func (j *CookieJar) Replace(records []model.StoredCookie) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.jar = standardJar()
	j.records = slices.DeleteFunc(slices.Clone(records), expiredCookie)
	for _, record := range j.records {
		cookie := httpCookie(record)
		j.jar.SetCookies(cookieURL(record.Host, record.Path), []*http.Cookie{cookie})
	}
}

func (j *CookieJar) Cookies(u *url.URL) []*http.Cookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.jar.Cookies(u)
}

// Matching returns full metadata in the order used by the standard jar.
func (j *CookieJar) Matching(u *url.URL) []model.Cookie {
	records := j.Entries()
	probe := standardJar()
	for i, record := range records {
		c := httpCookie(record)
		c.Value = strconv.Itoa(i)
		probe.SetCookies(cookieURL(record.Host, record.Path), []*http.Cookie{c})
	}
	matches := probe.Cookies(u)
	out := make([]model.Cookie, 0, len(matches))
	for _, sent := range matches {
		index, err := strconv.Atoi(sent.Value)
		if err != nil || index < 0 || index >= len(records) {
			continue
		}
		record := records[index]
		c := model.Cookie{
			Name: record.Name, Value: record.Value, Domain: record.Domain, Path: record.Path,
			Secure: record.Secure, HTTPOnly: record.HTTPOnly, SameSite: sameSite(http.SameSite(record.SameSite)),
		}
		if !record.Expires.IsZero() {
			c.Expires = record.Expires.UTC().Format(time.RFC3339)
		}
		out = append(out, c)
	}
	return out
}

func (j *CookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	host, err := idna.ToASCII(strings.TrimSuffix(u.Hostname(), "."))
	if err != nil || host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return
	}
	host = strings.ToLower(host)
	j.mu.Lock()
	defer j.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(j.records), expiredCookie)
	changed := len(next) != len(j.records)
	type appliedCookie struct {
		url    *url.URL
		cookie *http.Cookie
	}
	var applied []appliedCookie
	now := time.Now()
	for _, cookie := range cookies {
		if cookie == nil {
			continue
		}
		record, ok := acceptedCookie(host, u.Path, cookie)
		if !ok {
			continue
		}
		if cookie.MaxAge > 0 {
			const lastSecond = 253402300799 // 9999-12-31T23:59:59Z
			record.Expires = time.Unix(now.Unix()+min(int64(cookie.MaxAge), lastSecond-now.Unix()), int64(now.Nanosecond())).UTC()
		}
		index := slices.IndexFunc(next, func(old model.StoredCookie) bool { return sameCookie(old, record) })
		remove := cookie.MaxAge < 0 || expiredCookie(record)
		if remove {
			if index < 0 {
				continue
			}
			next = slices.Delete(next, index, index+1)
		} else if index < 0 {
			next = append(next, record)
		} else {
			next[index] = record
		}
		c := httpCookie(record)
		if remove {
			c.MaxAge = -1
		}
		applied = append(applied, appliedCookie{url: cookieURL(record.Host, record.Path), cookie: c})
		changed = true
	}
	if changed && j.save != nil {
		if err := j.save(next); err != nil {
			log.Printf("保存 Cookie: %v", err)
			return
		}
	}
	j.records = next
	for _, item := range applied {
		j.jar.SetCookies(item.url, []*http.Cookie{item.cookie})
	}
}

func acceptedCookie(host, requestPath string, c *http.Cookie) (model.StoredCookie, bool) {
	path := c.Path
	if !strings.HasPrefix(path, "/") {
		path = "/"
		if strings.HasPrefix(requestPath, "/") {
			if directory, _, _ := strings.CutLast(requestPath, "/"); directory != "" {
				path = directory
			}
		}
	}
	// Probe the same policy used by the live jar even for a deletion. The
	// synthetic HTTPS URL and explicit path let a valid cookie match itself.
	probe := *c
	probe.Path, probe.Expires, probe.MaxAge = path, time.Time{}, 0
	check := standardJar()
	u := cookieURL(host, path)
	check.SetCookies(u, []*http.Cookie{&probe})
	if len(check.Cookies(u)) != 1 {
		return model.StoredCookie{}, false
	}
	domain := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
	if domain == "" || net.ParseIP(host) != nil || strings.Contains(host, ":") {
		domain = host
	}
	return model.StoredCookie{
		Host: host, Domain: domain, DomainAttribute: c.Domain, Name: c.Name, Path: path,
		Value: c.Value, Secure: c.Secure, HTTPOnly: c.HttpOnly, Quoted: c.Quoted,
		SameSite: int(c.SameSite), Expires: c.Expires,
	}, true
}

func cookieURL(host, path string) *url.URL {
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return &url.URL{Scheme: "https", Host: host, Path: path}
}

func httpCookie(record model.StoredCookie) *http.Cookie {
	return &http.Cookie{Name: record.Name, Value: record.Value, Quoted: record.Quoted,
		Domain: record.DomainAttribute, Path: record.Path, Expires: record.Expires,
		Secure: record.Secure, HttpOnly: record.HTTPOnly, SameSite: http.SameSite(record.SameSite)}
}

func sameCookie(a, b model.StoredCookie) bool {
	return a.Domain == b.Domain && a.Path == b.Path && a.Name == b.Name
}

func expiredCookie(c model.StoredCookie) bool {
	return !c.Expires.IsZero() && !time.Now().Before(c.Expires)
}

func (j *CookieJar) Entries() []model.StoredCookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(j.records), expiredCookie)
}

// Edit changes or deletes one existing cookie with an exact domain, path and name.
func (j *CookieJar) Edit(domain, path, name string, value *string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(j.records), expiredCookie)
	index := slices.IndexFunc(next, func(c model.StoredCookie) bool {
		return strings.EqualFold(c.Domain, domain) && c.Path == path && c.Name == name
	})
	if index < 0 {
		return errors.New("Cookie 不存在或已过期")
	}
	record := next[index]
	if value == nil {
		next = slices.Delete(next, index, index+1)
	} else {
		record.Value = *value
		next[index] = record
	}
	c := httpCookie(record)
	if value == nil {
		c.MaxAge = -1
	} else if c.Valid() != nil {
		return errors.New("Cookie 值无效")
	}
	if j.save != nil {
		if err := j.save(next); err != nil {
			return err
		}
	}
	j.records = next
	j.jar.SetCookies(cookieURL(record.Host, record.Path), []*http.Cookie{c})
	return nil
}

func (j *CookieJar) Clear() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.save != nil {
		if err := j.save(nil); err != nil {
			return err
		}
	}
	j.jar = standardJar()
	j.records = nil
	return nil
}
