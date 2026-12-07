package engine

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"postgo/internal/model"
)

func TestAWSV4SignsStableInputsAndChangesWithPayload(t *testing.T) {
	now := time.Date(2020, 7, 12, 8, 0, 0, 0, time.UTC)
	auth := model.Auth{Type: "awsv4", Username: "fixture-access", Password: "fixture-secret", Region: "us-east-1", Service: "s3"}
	sign := func(body string) string {
		req, err := http.NewRequestWithContext(t.Context(), "PUT", "https://example.invalid/object%20name?partNumber=1", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if err := awsSign(req, auth, now); err != nil {
			t.Fatal(err)
		}
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
		if req.Header.Get("X-Amz-Content-Sha256") != digest || req.Header.Get("X-Amz-Date") != "20200712T080000Z" {
			t.Fatalf("changed sign date or body hash: %v", req.Header)
		}
		result := req.Header.Get("Authorization")
		if !strings.HasPrefix(result, "AWS4-HMAC-SHA256 Credential=fixture-access/20200712/us-east-1/s3/aws4_request, ") ||
			strings.Contains(result, auth.Password) {
			t.Fatalf("invalid authorization scheme: %s", result)
		}
		return result
	}
	first, repeat, changed := sign("body one"), sign("body one"), sign("body two")
	if first != repeat || first == changed {
		t.Fatal("signatures did not track payload")
	}
}

func TestAWSV4SignsOriginalOriginOnly(t *testing.T) {
	crossOrigin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Amz-Security-Token") != "" {
			t.Error("another origin received SigV4 authentication")
		}
		_, _ = io.WriteString(w, "redirected")
	}))
	defer crossOrigin.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if string(data) != "fixture body" || r.Header.Get("X-Amz-Security-Token") != "fixture-session" ||
			!strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
			t.Error("initial origin did not receive signed request")
		}
		http.Redirect(w, r, crossOrigin.URL, http.StatusSeeOther)
	}))
	defer origin.Close()
	request := model.Request{URL: origin.URL, Method: "POST", Body: model.Body{Type: "raw", Raw: "fixture body"},
		Auth: model.Auth{Type: "awsv4", Username: "fixture-access", Password: "fixture-secret",
			Token: "fixture-session", Service: "execute-api", Region: "us-east-1"}}
	response, err := Send(t.Context(), request, defaultOptions())
	if err != nil || response.Body != "redirected" {
		t.Fatalf("SigV4 request = %+v, error = %v", response, err)
	}
}
