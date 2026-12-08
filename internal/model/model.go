// Package model defines the data PostGo stores and sends between Go and the
// page. JSON names are the contract of the frontend.
package model

import "time"

// KV is a row of a key/value table: a query parameter, a header, a form
// field, a variable or a cookie.
type KV struct {
	ID          string `json:"id"`
	Key         string `json:"key"`
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
	Secret      bool   `json:"secret,omitzero"`
	// Kind is "text" for ordinary fields and "file" for form-data fields
	// whose value is a path.
	Kind string `json:"kind,omitempty"`
}

// Auth is the authorization of a request.
type Auth struct {
	Type     string `json:"type"` // inherit, none, basic, digest, bearer, apikey, awsv4, ntlm
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Token    string `json:"token,omitempty"`
	Key      string `json:"key,omitempty"`
	Value    string `json:"value,omitempty"`
	In       string `json:"in,omitempty"` // header, query
	Region   string `json:"region,omitempty"`
	Service  string `json:"service,omitempty"`
}

// GraphQLBody is the body of a GraphQL request.
type GraphQLBody struct {
	Query     string `json:"query"`
	Variables string `json:"variables,omitempty"`
}

// DataPart describes one cURL data argument. File contents are read at send time.
type DataPart struct {
	Text string `json:"text,omitempty"`
	Path string `json:"path,omitempty"`
	Mode string `json:"mode"`
}

// Body contains the editable request payload.
type Body struct {
	Type        string      `json:"type"` // none, raw, formdata, urlencoded, binary, graphql
	Raw         string      `json:"raw,omitempty"`
	Lang        string      `json:"lang,omitempty"` // json, text, xml, html, javascript
	FormData    []KV        `json:"formData,omitempty"`
	URLEncoded  []KV        `json:"urlEncoded,omitempty"`
	File        string      `json:"file,omitempty"`
	FileMode    string      `json:"fileMode,omitempty"`
	Data        []DataPart  `json:"data,omitempty"`
	DataInQuery bool        `json:"dataInQuery,omitempty"`
	GraphQL     GraphQLBody `json:"graphql,omitempty"`
}

// RequestSettings are per-request overrides of the global settings.
type RequestSettings struct {
	// FollowRedirects is nil when the global setting decides.
	FollowRedirects *bool `json:"followRedirects,omitempty"`
	// VerifyTLS is nil when the global setting decides.
	VerifyTLS *bool `json:"verifyTLS,omitempty"`
	// TimeoutMs is 0 when the global setting decides.
	TimeoutMs   int  `json:"timeoutMs,omitempty"`
	NoCookieJar bool `json:"noCookieJar,omitempty"`
	NoLog       bool `json:"noLog,omitempty"`
}

// CreatedRequest is a request added to a collection, with its item id.
type CreatedRequest struct {
	ItemID  string  `json:"itemId"`
	Request Request `json:"request"`
}

// Request is a saved or draft HTTP request.
type Request struct {
	ID          string          `json:"id,omitempty"`
	Name        string          `json:"name"`
	Method      string          `json:"method"`
	URL         string          `json:"url"`
	Params      []KV            `json:"params"`
	Headers     []KV            `json:"headers"`
	Body        Body            `json:"body"`
	Auth        Auth            `json:"auth"`
	Settings    RequestSettings `json:"settings"`
	Description string          `json:"description,omitempty"`
}

// Item is a folder or a request in a collection.
type Item struct {
	Auth        *Auth    `json:"auth,omitempty"`
	ID          string   `json:"id"`
	Kind        string   `json:"kind"` // folder, request
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Items       []Item   `json:"items,omitempty"`
	Request     *Request `json:"request,omitempty"`
}

// Collection is a tree of requests.
type Collection struct {
	Auth        *Auth  `json:"auth,omitempty"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Variables   []KV   `json:"variables"`
	Items       []Item `json:"items"`
}

// Environment is a set of variable values.
type Environment struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Variables []KV   `json:"variables"`
}

// Settings are the app's global HTTP and UI settings.
type Settings struct {
	TimeoutSec      int          `json:"timeoutSec"`
	FollowRedirects bool         `json:"followRedirects"`
	VerifyTLS       bool         `json:"verifyTLS"`
	ProxyURL        string       `json:"proxyUrl,omitempty"`
	Theme           string       `json:"theme"` // system, light, dark
	CodeFont        string       `json:"codeFont,omitempty"`
	MaxHistory      int          `json:"maxHistory"`
	TLSProfiles     []TLSProfile `json:"tlsProfiles,omitempty"`
}

type TLSProfile struct {
	Origin            string `json:"origin"`
	CA                string `json:"ca,omitempty"`
	ClientCertificate string `json:"clientCertificate,omitempty"`
	ClientKey         string `json:"clientKey,omitempty"`
}

// HeaderValue is one response header, with every value it had.
type HeaderValue struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

// Cookie is a cookie of a response or of the jar.
type Cookie struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Domain   string `json:"domain,omitempty"`
	Path     string `json:"path,omitempty"`
	Expires  string `json:"expires,omitempty"`
	Secure   bool   `json:"secure,omitempty"`
	HTTPOnly bool   `json:"httpOnly,omitempty"`
	SameSite string `json:"sameSite,omitempty"`
}

// StoredCookie preserves the origin and Domain attribute for correct replay.
type StoredCookie struct {
	Host            string    `json:"host"`
	Domain          string    `json:"domain"`
	DomainAttribute string    `json:"domainAttribute,omitempty"`
	Name            string    `json:"name"`
	Value           string    `json:"value"`
	Path            string    `json:"path"`
	Secure          bool      `json:"secure,omitzero"`
	HTTPOnly        bool      `json:"httpOnly,omitzero"`
	Quoted          bool      `json:"quoted,omitzero"`
	SameSite        int       `json:"sameSite,omitzero"`
	Expires         time.Time `json:"expires,omitzero"`
}

// Response is the answer of a request.
type Response struct {
	Status      int           `json:"status"`
	StatusText  string        `json:"statusText"`
	Protocol    string        `json:"protocol"`
	Headers     []HeaderValue `json:"headers"`
	Cookies     []Cookie      `json:"cookies"`
	Body        string        `json:"body"`
	SavedTo     string        `json:"savedTo,omitempty"`
	BodyBase64  string        `json:"bodyBase64,omitempty"`
	IsBinary    bool          `json:"isBinary"`
	ContentType string        `json:"contentType,omitempty"`
	Size        int           `json:"size"`
	DurationMs  int64         `json:"durationMs"`
	URL         string        `json:"url"`
	Redirects   []string      `json:"redirects,omitempty"`
	Truncated   bool          `json:"truncated,omitempty"`
	Warnings    []string      `json:"warnings,omitempty"`
	ReceivedAt  time.Time     `json:"receivedAt"`
}

// HistoryEntry is a request that was sent.
type HistoryEntry struct {
	ID            string    `json:"id"`
	At            time.Time `json:"at"`
	Request       Request   `json:"request"`
	Response      *Response `json:"response,omitempty"`
	Error         string    `json:"error,omitempty"`
	Source        string    `json:"source,omitempty"` // request, http, curl
	CollectionID  string    `json:"collectionId,omitempty"`
	ItemID        string    `json:"itemId,omitempty"`
	EnvironmentID string    `json:"environmentId,omitempty"`
	HasScope      bool      `json:"hasScope,omitempty"`
	FilePath      string    `json:"filePath,omitempty"`
	SourceTabID   string    `json:"sourceTabId,omitempty"`
	Redacted      bool      `json:"redacted,omitempty"`
}

// Workspace is everything PostGo saves.
type Workspace struct {
	Version           int            `json:"version"`
	Collections       []Collection   `json:"collections"`
	Environments      []Environment  `json:"environments"`
	ActiveEnvironment string         `json:"activeEnvironment"`
	Globals           []KV           `json:"globals"`
	History           []HistoryEntry `json:"history"`
	RecentHTTP        []string       `json:"recentHttp"`
	Settings          Settings       `json:"settings"`
}

// HTTPFile is a parsed .http / .rest file.
type HTTPFile struct {
	DiskRevision string            `json:"diskRevision,omitempty"`
	Path         string            `json:"path"`
	Name         string            `json:"name"`
	Content      string            `json:"content"`
	Variables    []KV              `json:"variables"`
	FileVars     map[string]string `json:"fileVars"`
	Requests     []HTTPRequest     `json:"requests"`
	Errors       []string          `json:"errors"`
}

// HTTPRequest is one request of an .http file.
type HTTPRequest struct {
	Index     int     `json:"index"`
	Name      string  `json:"name"`
	Method    string  `json:"method"`
	URL       string  `json:"url"`
	StartLine int     `json:"startLine"`
	EndLine   int     `json:"endLine"`
	Request   Request `json:"request"`
	HasScript bool    `json:"hasScript,omitempty"`
	Error     string  `json:"error,omitempty"`
}

// ImportResult holds what an import added.
type ImportResult struct {
	Collections  []Collection  `json:"collections"`
	Environments []Environment `json:"environments"`
	Warnings     []string      `json:"warnings"`
}

// EnvironmentData is the variable state of the workspace.
type EnvironmentData struct {
	Environments []Environment `json:"environments"`
	Active       string        `json:"active"`
	Globals      []KV          `json:"globals"`
}

// Bootstrap is what the page loads once at startup.
type Bootstrap struct {
	Workspace Workspace `json:"workspace"`
	Version   string    `json:"version"`
	Platform  string    `json:"platform"`
	DataDir   string    `json:"dataDir"`
	AppName   string    `json:"appName"`
	IsDev     bool      `json:"isDev"`
}

// SendOptions are the context of one send.
type SendOptions struct {
	ItemID           string            `json:"itemId,omitempty"`
	RunID            string            `json:"runId,omitempty"`
	FilePath         string            `json:"filePath,omitempty"`
	SourceTabID      string            `json:"sourceTabId,omitempty"`
	ApprovedFiles    []string          `json:"approvedFiles,omitempty"`
	ExactEnvironment bool              `json:"exactEnvironment,omitempty"`
	EnvironmentID    string            `json:"environmentId,omitempty"`
	CollectionID     string            `json:"collectionId,omitempty"`
	FileVars         map[string]string `json:"fileVars,omitempty"`
	Source           string            `json:"source,omitempty"`
	StreamID         string            `json:"streamId,omitempty"`
	FreezeAuth       bool              `json:"freezeAuth,omitempty"`
}

type StreamUpdate struct {
	ID       string    `json:"id"`
	Response *Response `json:"response,omitempty"`
	Chunk    string    `json:"chunk,omitempty"`
}

// CurlImport is a parsed cURL command, with things PostGo ignored.
type CurlImport struct {
	Request  Request  `json:"request"`
	Warnings []string `json:"warnings"`
}

// CurlOptions shape a generated cURL command.
type CurlOptions struct {
	ExactEnvironment bool              `json:"exactEnvironment,omitempty"`
	ItemID           string            `json:"itemId,omitempty"`
	EnvironmentID    string            `json:"environmentId,omitempty"`
	CollectionID     string            `json:"collectionId,omitempty"`
	FileVars         map[string]string `json:"fileVars,omitempty"`
	Resolve          bool              `json:"resolve"`
	Defaults         bool              `json:"defaults"`
	Shell            string            `json:"shell"` // bash, cmd, powershell
}

// OpenedFile is a text file chosen by the user.
type OpenedFile struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

// HistoryPage holds summary records and the number of records matching the query.
type HistoryPage struct {
	Entries []HistoryEntry `json:"entries"`
	Total   int            `json:"total"`
}
