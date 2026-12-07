package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	"postgo/internal/model"
)

type awsTransport struct {
	transport http.RoundTripper
	origin    *url.URL
	auth      model.Auth
}

func (t awsTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if !sameOrigin(t.origin, request.URL) || request.Header.Get("Authorization") != "" {
		return t.transport.RoundTrip(request)
	}
	signed := request.Clone(request.Context())
	if err := awsSign(signed, t.auth, time.Now()); err != nil {
		if signed.Body != nil {
			signed.Body.Close()
		}
		return nil, err
	}
	return t.transport.RoundTrip(signed)
}

func awsSign(request *http.Request, auth model.Auth, now time.Time) error {
	if auth.Username == "" || auth.Password == "" || auth.Region == "" || auth.Service == "" {
		return errors.New("AWS SigV4 需要 Access Key ID、Secret Access Key、区域和服务")
	}
	hash := sha256.New()
	if request.Body != nil && request.Body != http.NoBody {
		if request.GetBody == nil {
			return errors.New("无法重新读取 AWS SigV4 请求体")
		}
		body, err := request.GetBody()
		if err != nil {
			return err
		}
		defer body.Close()
		if _, err := io.Copy(hash, body); err != nil {
			return err
		}
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	request.Header.Set("X-Amz-Content-Sha256", digest)
	credentials := aws.Credentials{AccessKeyID: auth.Username, SecretAccessKey: auth.Password, SessionToken: auth.Token}
	signer := v4.NewSigner()
	return signer.SignHTTP(request.Context(), credentials, request, digest, auth.Service, auth.Region, now.UTC(), func(o *v4.SignerOptions) {
		o.DisableURIPathEscaping = strings.EqualFold(auth.Service, "s3")
	})
}
