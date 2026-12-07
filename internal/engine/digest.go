package engine

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type digestTransport struct {
	transport          http.RoundTripper
	origin             *url.URL
	username, password string
}

func (t digestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := t.transport.RoundTrip(request)
	if err != nil || response.StatusCode != http.StatusUnauthorized || !sameOrigin(t.origin, request.URL) ||
		request.Header.Get("Authorization") != "" {
		return response, err
	}
	challenge := chooseDigest(response.Header.Values("WWW-Authenticate"))
	if challenge == nil || (request.Body != nil && request.GetBody == nil) {
		return response, nil
	}
	retry := request.Clone(request.Context())
	if request.Body != nil {
		retry.Body, err = request.GetBody()
		if err != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	response.Body.Close()
			return nil, err
		}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	response.Body.Close()
	var nonce [16]byte
	rand.Read(nonce[:])
	retry.Header.Set("Authorization", challenge.header(retry.Method, retry.URL.RequestURI(), t.username, t.password, hex.EncodeToString(nonce[:])))
	return t.transport.RoundTrip(retry)
}

type digestChallenge struct {
	params    map[string]string
	algorithm string
	qop       string
	hasher    func() hash.Hash
	strength  int
	session   bool
}

func chooseDigest(headers []string) *digestChallenge {
	var best *digestChallenge
	for _, header := range headers {
		var parameters map[string]string
		for _, segment := range splitChallenge(header) {
			segment = strings.TrimSpace(segment)
			key, value, hasValue := strings.Cut(segment, "=")
			if len(segment) > len("digest") && strings.EqualFold(segment[:len("digest")], "digest") &&
				(segment[len("digest")] == ' ' || segment[len("digest")] == '\t') {
				if candidate := digestFrom(parameters); candidate != nil && (best == nil || candidate.strength > best.strength) {
					best = candidate
				}
				parameters = make(map[string]string)
				key = key[len("digest")+1:]
			} else if !hasValue || strings.ContainsAny(strings.TrimSpace(key), " \t") {
				if candidate := digestFrom(parameters); candidate != nil && (best == nil || candidate.strength > best.strength) {
					best = candidate
				}
				parameters = nil
			}
			if parameters != nil && hasValue {
				parameters[strings.ToLower(strings.TrimSpace(key))] = decodeDigestValue(strings.TrimSpace(value))
			}
		}
		if candidate := digestFrom(parameters); candidate != nil && (best == nil || candidate.strength > best.strength) {
			best = candidate
		}
	}
	return best
}

func splitChallenge(text string) []string {
	var parts []string
	start := 0
	quoted, escaped := false, false
	for i := range len(text) {
		switch ch := text[i]; {
		case escaped:
			escaped = false
		case quoted && ch == '\\':
			escaped = true
		case ch == '"':
			quoted = !quoted
		case !quoted && ch == ',':
			parts = append(parts, text[start:i])
			start = i + 1
		}
	}
	return append(parts, text[start:])
}

func decodeDigestValue(value string) string {
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return value
	}
	var decoded strings.Builder
	for i := 1; i < len(value)-1; i++ {
		if value[i] == '\\' && i+1 < len(value)-1 {
			i++
		}
		decoded.WriteByte(value[i])
	}
	return decoded.String()
}

func digestFrom(params map[string]string) *digestChallenge {
	if _, hasRealm := params["realm"]; !hasRealm || params["nonce"] == "" {
		return nil
	}
	c := &digestChallenge{params: params, algorithm: params["algorithm"]}
	if c.algorithm == "" {
		c.algorithm = "MD5"
	}
	algorithm, sess := strings.CutSuffix(strings.ToUpper(c.algorithm), "-SESS")
	c.session = sess
	switch algorithm {
	case "SHA-512-256":
		c.hasher, c.strength = sha512.New512_256, 3
	case "SHA-256":
		c.hasher, c.strength = sha256.New, 2
	case "MD5":
		c.hasher, c.strength = md5.New, 1
	default:
		return nil
	}
	if qop := params["qop"]; qop != "" {
		for supported := range strings.SplitSeq(qop, ",") {
			if strings.EqualFold(strings.TrimSpace(supported), "auth") {
				c.qop = "auth"
				break
			}
		}
		if c.qop == "" {
			return nil
		}
	}
	return c
}

func (c digestChallenge) header(method, target, user, password, clientNonce string) string {
	hashText := func(text string) string {
		hash := c.hasher()
		_, _ = io.WriteString(hash, text)
		return hex.EncodeToString(hash.Sum(nil))
	}
	realm, nonce := c.params["realm"], c.params["nonce"]
	a1 := hashText(user + ":" + realm + ":" + password)
	if c.session {
		a1 = hashText(a1 + ":" + nonce + ":" + clientNonce)
	}
	a2 := hashText(method + ":" + target)
	const sequence = "00000001"
	result := a1 + ":" + nonce + ":"
	if c.qop != "" {
		result += sequence + ":" + clientNonce + ":" + c.qop + ":"
	}
	userhash := strings.EqualFold(c.params["userhash"], "true")
	if userhash {
		user = hashText(user + ":" + realm)
	}
	quote := func(key, value string) string {
		return key + "=\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(value) + "\""
	}
	fields := []string{quote("username", user), quote("realm", realm), quote("nonce", nonce), quote("uri", target),
		quote("response", hashText(result+a2)), "algorithm=" + c.algorithm}
	if opaque := c.params["opaque"]; opaque != "" {
		fields = append(fields, quote("opaque", opaque))
	}
	if c.qop != "" {
		fields = append(fields, "qop="+c.qop, "nc="+sequence)
	}
	if c.qop != "" || c.session {
		fields = append(fields, quote("cnonce", clientNonce))
	}
	if userhash {
		fields = append(fields, "userhash=true")
	}
	return "Digest " + strings.Join(fields, ", ")
}
