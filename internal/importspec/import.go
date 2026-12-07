package importspec

import (
	json "encoding/json/v2"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"postgo/internal/idgen"
	"postgo/internal/model"
	"postgo/internal/query"
)

func newCollection(name string) model.Collection {
	return model.Collection{ID: idgen.New("col_"), Name: name, Items: []model.Item{}, Variables: []model.KV{}}
}

func addRequest(collection *model.Collection, request model.Request) {
	request.ID = idgen.New("req_")
	collection.Items = append(collection.Items, model.Item{ID: idgen.New("itm_"), Kind: "request", Name: request.Name, Request: &request})
}

func newRequest(name, method, address string) model.Request {
	return model.Request{Name: name, Method: method, URL: address,
		Headers: []model.KV{}, Params: query.Parse(address), Body: model.Body{Type: "none"},
		Auth: model.Auth{Type: "none"}}
}

func row(key, value string, enabled bool) model.KV {
	return model.KV{ID: idgen.New("kv_"), Key: key, Value: value, Enabled: enabled}
}

func language(contentType string) string {
	media, _, _ := mime.ParseMediaType(contentType)
	switch {
	case strings.HasSuffix(media, "/json"), strings.HasSuffix(media, "+json"):
		return "json"
	case strings.HasSuffix(media, "/xml"), strings.HasSuffix(media, "+xml"):
		return "xml"
	case media == "text/html":
		return "html"
	default:
		return "text"
	}
}

type harField struct {
	Name, Value, FileName string
}

// HAR imports request data only. Capture files can contain live credentials.
func HAR(data []byte) (model.Collection, []string, error) {
	var document struct {
		Log struct {
			Entries []struct {
				Request struct {
					Method      string     `json:"method"`
					URL         string     `json:"url"`
					Headers     []harField `json:"headers"`
					QueryString []harField `json:"queryString"`
					Cookies     []harField `json:"cookies"`
					PostData    *struct {
						MIMEType string     `json:"mimeType"`
						Text     *string    `json:"text"`
						Params   []harField `json:"params"`
					} `json:"postData"`
				} `json:"request"`
			} `json:"entries"`
		} `json:"log"`
	}
	if err := json.Unmarshal(data, &document, json.MatchCaseInsensitiveNames(true)); err != nil {
		return model.Collection{}, nil, fmt.Errorf("HAR JSON 无效：%w", err)
	}
	collection := newCollection("HAR 请求")
	var warnings []string
	for i, entry := range document.Log.Entries {
		source := entry.Request
		u, err := url.Parse(source.URL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || source.Method == "" {
			warnings = append(warnings, fmt.Sprintf("跳过 HAR 中第 %d 条无效 HTTP 请求", i+1))
			continue
		}
		name := strings.ToUpper(source.Method) + " " + u.Hostname() + u.EscapedPath()
		r := newRequest(name, strings.ToUpper(source.Method), source.URL)
		headers := make(http.Header)
		for _, header := range source.Headers {
			switch strings.ToLower(header.Name) {
			case "", "host", "content-length", "transfer-encoding", "connection", "proxy-connection":
				continue
			}
			if !strings.HasPrefix(header.Name, ":") {
				headers.Add(header.Name, header.Value)
				r.Headers = append(r.Headers, row(header.Name, header.Value, true))
			}
		}
		if len(headers.Values("Cookie")) == 0 {
			var cookies []string
			for _, value := range source.Cookies {
				c := http.Cookie{Name: value.Name, Value: value.Value}
				if c.Valid() == nil {
					cookies = append(cookies, c.String())
				}
			}
			if len(cookies) != 0 {
				r.Headers = append(r.Headers, row("Cookie", strings.Join(cookies, "; "), true))
			}
		}
		if len(r.Params) == 0 {
			for _, param := range source.QueryString {
				r.Params = append(r.Params, row(param.Name, param.Value, true))
			}
		}
		if post := source.PostData; post != nil {
			media, _, _ := mime.ParseMediaType(post.MIMEType)
			switch {
			case (media == "application/x-www-form-urlencoded" || media == "multipart/form-data") && len(post.Params) > 0:
				r.Body.Type = "urlencoded"
				if media == "multipart/form-data" {
					r.Body.Type = "formdata"
					for i := range r.Headers {
						if strings.EqualFold(r.Headers[i].Key, "Content-Type") {
							r.Headers[i].Enabled = false
						}
					}
				} else if post.MIMEType != "" && len(headers.Values("Content-Type")) == 0 {
					r.Headers = append(r.Headers, row("Content-Type", post.MIMEType, true))
				}
				for _, field := range post.Params {
					if field.FileName != "" {
						warnings = append(warnings, fmt.Sprintf("第 %d 条 HAR 请求包含文件字段，请重新选择附件", i+1))
						continue
					}
					if r.Body.Type == "urlencoded" {
						r.Body.URLEncoded = append(r.Body.URLEncoded, row(field.Name, field.Value, true))
					} else {
						r.Body.FormData = append(r.Body.FormData, row(field.Name, field.Value, true))
					}
				}
			case post.Text != nil && *post.Text != "":
				if post.MIMEType != "" && len(headers.Values("Content-Type")) == 0 {
					r.Headers = append(r.Headers, row("Content-Type", post.MIMEType, true))
				}
				r.Body = model.Body{Type: "raw", Lang: language(post.MIMEType), Raw: *post.Text}
			case media == "application/x-www-form-urlencoded" || media == "multipart/form-data":
				if media == "multipart/form-data" {
					r.Body.Type = "formdata"
					for i := range r.Headers {
						if strings.EqualFold(r.Headers[i].Key, "Content-Type") {
							r.Headers[i].Enabled = false
						}
					}
				} else {
					r.Body.Type = "urlencoded"
					if post.MIMEType != "" && len(headers.Values("Content-Type")) == 0 {
						r.Headers = append(r.Headers, row("Content-Type", post.MIMEType, true))
					}
				}
			}
		}
		addRequest(&collection, r)
	}
	if len(collection.Items) == 0 {
		return model.Collection{}, warnings, errors.New("HAR 中没有可导入的 HTTP 请求")
	}
	return collection, warnings, nil
}
