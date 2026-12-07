package main

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"slices"
	"strconv"
	"strings"

	"postgo/internal/engine"
	"postgo/internal/idgen"
	"postgo/internal/model"
)

// ExtractResponseVariable resolves a JSON Pointer and upserts a single environment row.
func (a *API) ExtractResponseVariable(body, pointer, environmentID, key string) error {
	key = strings.TrimSpace(key)
	if key == "" || strings.ContainsAny(key, "{} \t\r\n") || strings.HasPrefix(key, "$") {
		return errors.New("请填写可在模板中使用的变量名")
	}
	value, err := jsonPointer(body, pointer)
	if err != nil {
		return err
	}
	a.workspaceMu.RLock()
	defer a.workspaceMu.RUnlock()
	return a.store.EditEnvironment(environmentID, func(env *model.Environment) {
		// Variable lookup uses the last enabled row for a name.
		for index, variable := range slices.Backward(env.Variables) {
			if variable.Key == key {
				env.Variables[index].Value = value
				env.Variables[index].Enabled = true
				return
			}
		}
		env.Variables = append(env.Variables, model.KV{ID: idgen.New("v_"), Key: key, Value: value, Enabled: true,
			Secret: model.IsSensitiveName(key)})
	})
}

func jsonPointer(body, pointer string) (string, error) {
	if len(body) > engine.MaxBody {
		return "", errors.New("响应过大")
	}
	current := jsontext.Value(strings.TrimSpace(body))
	if !current.IsValid() {
		return "", errors.New("响应不是完整且字段唯一的 JSON")
	}
	if pointer != "" {
		path, ok := strings.CutPrefix(pointer, "/")
		if !ok {
			return "", errors.New("JSON 指针必须以 / 开头")
		}
		for part := range strings.SplitSeq(path, "/") {
			for rest := part; ; {
				_, escape, found := strings.Cut(rest, "~")
				if !found {
					break
				}
				if escape == "" || (escape[0] != '0' && escape[0] != '1') {
					return "", errors.New("JSON 指针包含无效转义")
				}
				rest = escape[1:]
			}
			key := strings.NewReplacer("~1", "/", "~0", "~").Replace(part)
			switch current.Kind() {
			case '{':
				var fields map[string]jsontext.Value
				if err := json.Unmarshal(current, &fields); err != nil {
					return "", err
				}
				current = fields[key]
			case '[':
				index, err := strconv.Atoi(key)
				if err != nil || index < 0 || strconv.Itoa(index) != key {
					return "", errors.New("JSON 数组索引无效")
				}
				var fields []jsontext.Value
				if err := json.Unmarshal(current, &fields); err != nil {
					return "", err
				}
				current = nil
				if index < len(fields) {
					current = fields[index]
				}
			default:
				current = nil
			}
			if current == nil {
				return "", errors.New("响应中没有该 JSON 指针")
			}
		}
	}
	if current.Kind() == '"' {
		var value string
		err := json.Unmarshal(current, &value)
		return value, err
	}
	return string(current), nil
}
