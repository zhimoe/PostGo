package engine

import (
	"encoding/base64"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"postgo/internal/model"
)

func TestNTLMConnectionBoundHandshake(t *testing.T) {
	for _, closeConnection := range []bool{false, true} {
		name := "connection reused"
		if closeConnection {
			name = "connection closed after challenge"
		}
		t.Run(name, func(t *testing.T) {
			const body = "fixture payload"
			var challengeConn atomic.Pointer[string]
			var authenticated atomic.Bool
			var challenge [48]byte
			copy(challenge[:], "NTLMSSP\x00")
			binary.LittleEndian.PutUint32(challenge[8:], 2)
			binary.LittleEndian.PutUint32(challenge[20:], 1) // Unicode
			copy(challenge[24:], "test1234")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, _ := io.ReadAll(r.Body)
				if string(data) != body || r.ProtoMajor != 1 {
					t.Error("NTLM changed protocol or body")
				}
				auth := r.Header.Get("Authorization")
				if auth == "" {
					w.Header().Set("WWW-Authenticate", `Basic realm="fixture", NTLM`)
					w.WriteHeader(401)
					return
				}
				token, ok := strings.CutPrefix(auth, "NTLM ")
				message, err := base64.StdEncoding.DecodeString(token)
				if !ok || err != nil || len(message) < 12 {
					t.Error("wrong authentication scheme")
					w.WriteHeader(401)
					return
				}
				switch binary.LittleEndian.Uint32(message[8:]) {
				case 1:
					remoteAddr := r.RemoteAddr
					challengeConn.Store(&remoteAddr)
					if closeConnection {
						w.Header().Set("Connection", "close")
					}
					w.Header().Set("WWW-Authenticate", "NTLM "+base64.StdEncoding.EncodeToString(challenge[:]))
					w.WriteHeader(401)
				case 3:
					if original := challengeConn.Load(); original == nil || r.RemoteAddr != *original {
						t.Error("authentication token moved to another connection")
					}
					authenticated.Store(true)
					_, _ = io.WriteString(w, "signed")
				default:
					t.Error("unexpected NTLM message")
					w.WriteHeader(401)
				}
			}))
			defer server.Close()
			req := model.Request{URL: server.URL, Method: "POST", Body: model.Body{Type: "raw", Raw: body},
				Auth: model.Auth{Type: "ntlm", Username: "TEST\\user", Password: "fixture"}}
			response, err := Send(t.Context(), req, defaultOptions())
			if closeConnection {
				if err == nil || authenticated.Load() {
					t.Fatalf("authenticated after connection closed: %+v, %v", response, err)
				}
			} else if err != nil || !authenticated.Load() || response.Body != "signed" {
				t.Fatalf("NTLM handshake = %+v, %v", response, err)
			}
		})
	}
}
