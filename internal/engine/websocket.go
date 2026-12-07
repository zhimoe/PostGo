package engine

import (
	"net/http"

	"postgo/internal/model"
)

// WebSocketClient applies workspace settings to native WebSocket handshakes.
func WebSocketClient(settings func() model.Settings) *http.Client {
	return &http.Client{
		Transport: socketTransport{settings: settings},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return http.ErrUseLastResponse
			}
			if len(via) > 0 && !sameOrigin(r.URL, via[0].URL) {
				for name := range r.Header {
					if model.IsSensitiveName(name) {
						r.Header.Del(name)
					}
				}
				r.URL.User = nil
				r.Header.Del("Referer")
			}
			return nil
		},
	}
}

type socketTransport struct {
	settings func() model.Settings
}

func (t socketTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	settings := t.settings()
	base, err := transportFor(settings.VerifyTLS, settings.ProxyURL)
	if err != nil {
		return nil, err
	}
	base = http1Transport(base)
	defer base.CloseIdleConnections()
	transport, closeIdle, err := tlsTransport(base, request.URL, settings.TLSProfiles)
	if err != nil {
		return nil, err
	}
	defer closeIdle()
	return transport.RoundTrip(request)
}

func http1Transport(base *http.Transport) *http.Transport {
	transport := base.Clone()
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP1(true)
	return transport
}
