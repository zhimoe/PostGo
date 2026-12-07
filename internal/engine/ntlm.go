package engine

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/Azure/go-ntlmssp"
)

var errNTLMConnectionChanged = errors.New("NTLM 握手的连接已断开")

// ntlmConnection reserves one HTTP/1.1 connection per host and disallows a
// new connection while sending the response to a connection-bound challenge.
func ntlmConnection(base *http.Transport) (*http.Transport, *atomic.Bool) {
	transport := http1Transport(base)
	transport.MaxConnsPerHost = 1
	transport.MaxIdleConnsPerHost = 1
	guard := new(atomic.Bool)
	dial := transport.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if guard.Load() {
			return nil, errNTLMConnectionChanged
		}
		return dial(ctx, network, address)
	}
	return transport, guard
}

type ntlmTransport struct {
	transport          http.RoundTripper
	origin             *url.URL
	username, password string
	guard              *atomic.Bool
}

func (t ntlmTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if !sameOrigin(t.origin, request.URL) || request.Header.Get("Authorization") != "" {
		return t.transport.RoundTrip(request)
	}
	if t.username == "" {
		if request.Body != nil {
			request.Body.Close()
		}
		return nil, errors.New("请输入 NTLM 用户名，例如 DOMAIN\\username")
	}
	first, err := t.transport.RoundTrip(request)
	if err != nil || first.StatusCode != http.StatusUnauthorized ||
		(request.Body != nil && request.GetBody == nil) {
		return first, err
	}
	if _, found := ntlmChallengeToken(first); !found {
		return first, nil
	}
	if err := closeNTLMChallenge(first); err != nil {
		return nil, err
	}
	message, err := ntlmssp.NewNegotiateMessage("", "")
	if err != nil {
		return nil, err
	}
	challenge, err := t.send(request, message)
	if err != nil || challenge.StatusCode != http.StatusUnauthorized {
		return challenge, err
	}
	token, _ := ntlmChallengeToken(challenge)
	if token == "" {
		return challenge, nil
	}
	if err := closeNTLMChallenge(challenge); err != nil {
		return nil, err
	}
	decoded, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		return nil, errors.New("NTLM 挑战编码无效")
	}
	message, err = ntlmssp.NewAuthenticateMessage(decoded, t.username, t.password, nil)
	if err != nil {
		return nil, err
	}
	t.guard.Store(true)
	defer t.guard.Store(false)
	return t.send(request, message)
}

func (t ntlmTransport) send(request *http.Request, message []byte) (*http.Response, error) {
	copy := request.Clone(request.Context())
	if request.Body != nil {
		var err error
		copy.Body, err = request.GetBody()
		if err != nil {
			return nil, err
		}
	}
	copy.Header.Set("Authorization", "NTLM "+base64.StdEncoding.EncodeToString(message))
	return t.transport.RoundTrip(copy)
}

func ntlmChallengeToken(response *http.Response) (string, bool) {
	for _, line := range response.Header.Values("WWW-Authenticate") {
		for _, part := range splitChallenge(line) {
			fields := strings.Fields(part)
			if len(fields) > 0 && strings.EqualFold(fields[0], "NTLM") {
				if len(fields) == 2 {
					return fields[1], true
				}
				return "", true
			}
		}
	}
	return "", false
}

func closeNTLMChallenge(response *http.Response) error {
	defer response.Body.Close()
	const limit = 64 << 10
	n, err := io.Copy(io.Discard, io.LimitReader(response.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return errors.New("NTLM 握手响应超过 64 KiB")
	}
	return nil
}
