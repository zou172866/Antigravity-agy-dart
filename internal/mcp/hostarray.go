package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
)

// ErrHostCorruption is returned when the host serializes an array parameter as a
// malformed string or with empty/non-object elements.
var ErrHostCorruption = errors.New("HOST_SERIALIZATION_CORRUPTION")

// HostArray decodes either a JSON array or a JSON-stringified array, rejecting
// host-corrupted empty or non-object elements with ErrHostCorruption.
type HostArray[T any] []T

func (a *HostArray[T]) UnmarshalJSON(b []byte) error {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*a = nil
		return nil
	}

	var arrayBytes []byte
	switch trimmed[0] {
	case '[':
		arrayBytes = trimmed
	case '"':
		var rawStr string
		if err := json.Unmarshal(trimmed, &rawStr); err != nil {
			return ErrHostCorruption
		}
		inner := bytes.TrimSpace([]byte(rawStr))
		if len(inner) == 0 || inner[0] != '[' {
			return ErrHostCorruption
		}
		arrayBytes = inner
	default:
		return ErrHostCorruption
	}

	var rawElems []json.RawMessage
	if err := json.Unmarshal(arrayBytes, &rawElems); err != nil {
		return ErrHostCorruption
	}

	elemType := reflect.TypeOf((*T)(nil)).Elem()
	expectObject := elemType.Kind() == reflect.Struct || elemType.Kind() == reflect.Map

	out := make([]T, 0, len(rawElems))
	for _, elem := range rawElems {
		et := bytes.TrimSpace(elem)
		if len(et) == 0 || bytes.Equal(et, []byte("null")) {
			return ErrHostCorruption
		}
		if expectObject && et[0] != '{' {
			return ErrHostCorruption
		}
		var item T
		if err := json.Unmarshal(et, &item); err != nil {
			return ErrHostCorruption
		}
		out = append(out, item)
	}
	*a = out
	return nil
}
