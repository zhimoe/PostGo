package model

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"strings"
)

// GraphQLPayload renders the document and its variables without converting numbers to floats.
func GraphQLPayload(body GraphQLBody, resolve func(string) string) ([]byte, error) {
	payload := struct {
		Query     string         `json:"query"`
		Variables jsontext.Value `json:"variables,omitempty"`
	}{Query: resolve(body.Query)}
	if variables := strings.TrimSpace(resolve(body.Variables)); variables != "" {
		payload.Variables = jsontext.Value(variables)
		if !payload.Variables.IsValid() {
			return nil, errors.New("GraphQL Variables 不是合法 JSON")
		}
	}
	return json.Marshal(payload)
}
