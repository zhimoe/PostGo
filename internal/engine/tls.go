package engine

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"postgo/internal/model"
)

func profileOrigin(profile model.TLSProfile) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(profile.Origin))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("TLS 配置需要 HTTPS 源地址，例如 https://api.example.com:8443")
	}
	return u, nil
}

func profileTLS(profile model.TLSProfile, base *tls.Config) (*tls.Config, error) {
	conf := base.Clone()
	if profile.ClientCertificate != "" || profile.ClientKey != "" {
		pair, err := tls.X509KeyPair([]byte(profile.ClientCertificate), []byte(profile.ClientKey))
		if err != nil {
			return nil, fmt.Errorf("客户端证书或私钥无效：%w", err)
		}
		conf.Certificates = []tls.Certificate{pair}
	}
	if profile.CA != "" {
		roots, err := x509.SystemCertPool()
		if err != nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM([]byte(profile.CA)) {
			return nil, errors.New("自定义 CA 没有可用的 PEM 证书")
		}
		conf.RootCAs = roots
	}
	return conf, nil
}

func ValidateTLSProfiles(profiles []model.TLSProfile) error {
	seen := make([]*url.URL, 0, len(profiles))
	for _, profile := range profiles {
		origin, err := profileOrigin(profile)
		if err != nil {
			return err
		}
		for _, existing := range seen {
			if sameOrigin(origin, existing) {
				return errors.New("同一个 HTTPS 源只能有一个 TLS 配置")
			}
		}
		seen = append(seen, origin)
		if profile.CA == "" && profile.ClientCertificate == "" && profile.ClientKey == "" {
			return errors.New("请填写自定义 CA 或客户端证书与私钥")
		}
		if _, err := profileTLS(profile, &tls.Config{}); err != nil {
			return err
		}
	}
	return nil
}

type originTransport struct {
	origin           *url.URL
	fallback, custom *http.Transport
}

func (t originTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if !sameOrigin(t.origin, request.URL) {
		return t.fallback.RoundTrip(request)
	}
	if t.custom.Proxy != nil {
		proxy, err := t.custom.Proxy(request)
		if err != nil {
			return nil, err
		}
		if proxy != nil && proxy.Scheme == "https" {
			return nil, errors.New("配置了自定义 TLS 的请求无法使用 HTTPS 代理")
		}
	}
	return t.custom.RoundTrip(request)
}

func tlsTransport(base *http.Transport, origin *url.URL, profiles []model.TLSProfile) (http.RoundTripper, func(), error) {
	if origin == nil || !strings.EqualFold(origin.Scheme, "https") {
		return base, func() {}, nil
	}
	for _, profile := range profiles {
		u, err := profileOrigin(profile)
		if err != nil {
			continue
		}
		if sameOrigin(u, origin) {
			conf, err := profileTLS(profile, base.TLSClientConfig)
			if err != nil {
				return nil, nil, err
			}
			custom := base.Clone()
			custom.TLSClientConfig = conf
			return originTransport{origin: u, fallback: base, custom: custom}, custom.CloseIdleConnections, nil
		}
	}
	return base, func() {}, nil
}
