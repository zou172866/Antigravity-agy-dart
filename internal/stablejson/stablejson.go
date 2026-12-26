package stablejson

import (
	"bytes"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

type Field struct {
	Key   string
	Value any
}

type Ordered []Field

func (o Ordered) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, f := range o {
		if i > 0 {
			buf.WriteByte(',')
		}
		keyBytes, err := encodeStringNoHTML(f.Key)
		if err != nil {
			return nil, err
		}
		valBytes, err := Marshal(f.Value)
		if err != nil {
			return nil, err
		}
		buf.Write(keyBytes)
		buf.WriteByte(':')
		buf.Write(valBytes)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

var (
	orderedType       = reflect.TypeFor[Ordered]()
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

func hasCustomMarshaler(t reflect.Type) bool {
	if t == orderedType || (t.Kind() == reflect.Pointer && t.Elem() == orderedType) {
		return false
	}
	return t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType)
}

func Marshal(v any) ([]byte, error) {
	switch tv := v.(type) {
	case nil:
		return []byte("null"), nil
	case Ordered:
		return tv.MarshalJSON()
	case *Ordered:
		if tv == nil {
			return []byte("null"), nil
		}
		return tv.MarshalJSON()
	case []any:
		var out bytes.Buffer
		out.WriteByte('[')
		for i, elem := range tv {
			if i > 0 {
				out.WriteByte(',')
			}
			eb, err := Marshal(elem)
			if err != nil {
				return nil, err
			}
			out.Write(eb)
		}
		out.WriteByte(']')
		return out.Bytes(), nil
	case map[string]any:
		if tv == nil {
			return []byte("null"), nil
		}
		keys := make([]string, 0, len(tv))
		for k := range tv {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		var out bytes.Buffer
		out.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				out.WriteByte(',')
			}
			kb, err := encodeStringNoHTML(k)
			if err != nil {
				return nil, err
			}
			vb, err := Marshal(tv[k])
			if err != nil {
				return nil, err
			}
			out.Write(kb)
			out.WriteByte(':')
			out.Write(vb)
		}
		out.WriteByte('}')
		return out.Bytes(), nil
	}

	rv := reflect.ValueOf(v)
	if !hasCustomMarshaler(rv.Type()) {
		for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
			if rv.IsNil() {
				return []byte("null"), nil
			}
			rv = rv.Elem()
			if hasCustomMarshaler(rv.Type()) {
				break
			}
		}
		if rv.Type() == orderedType {
			return rv.Interface().(Ordered).MarshalJSON()
		}
		if !hasCustomMarshaler(rv.Type()) {
			switch rv.Kind() {
			case reflect.Slice:
				if rv.IsNil() {
					return []byte("null"), nil
				}
				if rv.Type().Elem().Kind() != reflect.Uint8 {
					return marshalSeq(rv)
				}
			case reflect.Array:
				return marshalSeq(rv)
			case reflect.Map:
				if rv.IsNil() {
					return []byte("null"), nil
				}
				if rv.Type().Key().Kind() == reflect.String {
					return marshalStringMap(rv)
				}
			case reflect.Struct:
				if containsOrdered(rv, nil) {
					return marshalStructWithOrdered(rv)
				}
			}
		}
	}

	var raw bytes.Buffer
	enc := json.NewEncoder(&raw)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}

	dec := json.NewDecoder(bytes.NewReader(raw.Bytes()))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return nil, err
	}

	var out bytes.Buffer
	if err := writeCanonical(&out, tree); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func marshalSeq(rv reflect.Value) ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('[')
	for i := range rv.Len() {
		if i > 0 {
			out.WriteByte(',')
		}
		eb, err := Marshal(rv.Index(i).Interface())
		if err != nil {
			return nil, err
		}
		out.Write(eb)
	}
	out.WriteByte(']')
	return out.Bytes(), nil
}

func marshalStringMap(rv reflect.Value) ([]byte, error) {
	type kv struct {
		k string
		v any
	}
	pairs := make([]kv, 0, rv.Len())
	iter := rv.MapRange()
	for iter.Next() {
		pairs = append(pairs, kv{k: iter.Key().String(), v: iter.Value().Interface()})
	}
	slices.SortFunc(pairs, func(a, b kv) int {
		return strings.Compare(a.k, b.k)
	})
	var out bytes.Buffer
	out.WriteByte('{')
	for i, p := range pairs {
		if i > 0 {
			out.WriteByte(',')
		}
		kb, err := encodeStringNoHTML(p.k)
		if err != nil {
			return nil, err
		}
		vb, err := Marshal(p.v)
		if err != nil {
			return nil, err
		}
		out.Write(kb)
		out.WriteByte(':')
		out.Write(vb)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

type visitKey struct {
	ptr uintptr
	typ reflect.Type
}

func containsOrdered(rv reflect.Value, seen map[visitKey]bool) bool {
	if !rv.IsValid() {
		return false
	}
	if rv.Type() == orderedType {
		return true
	}
	switch rv.Kind() {
	case reflect.Interface:
		return !rv.IsNil() && containsOrdered(rv.Elem(), seen)
	case reflect.Pointer:
		if rv.IsNil() {
			return false
		}
		if rv.Elem().Type() == orderedType {
			return true
		}
		k := visitKey{ptr: rv.Pointer(), typ: rv.Type()}
		if seen == nil {
			seen = make(map[visitKey]bool)
		}
		if seen[k] {
			return false
		}
		seen[k] = true
		return containsOrdered(rv.Elem(), seen)
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return false
		}
		for i := range rv.Len() {
			if containsOrdered(rv.Index(i), seen) {
				return true
			}
		}
	case reflect.Map:
		if rv.IsNil() {
			return false
		}
		iter := rv.MapRange()
		for iter.Next() {
			if containsOrdered(iter.Value(), seen) {
				return true
			}
		}
	case reflect.Struct:
		for i := range rv.NumField() {
			f := rv.Type().Field(i)
			if !f.IsExported() {
				continue
			}
			if containsOrdered(rv.Field(i), seen) {
				return true
			}
		}
	}
	return false
}

type structFieldVal struct {
	name      string
	val       reflect.Value
	omitempty bool
	omitzero  bool
	asString  bool
}

func collectStructFields(rv reflect.Value, out []structFieldVal) []structFieldVal {
	rt := rv.Type()
	for i := range rt.NumField() {
		sf := rt.Field(i)
		fv := rv.Field(i)
		tag := sf.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if sf.Anonymous && name == "" {
			if !sf.IsExported() && fv.Kind() != reflect.Struct && fv.Kind() != reflect.Pointer {
				continue
			}
			ev := fv
			if ev.Kind() == reflect.Pointer {
				if ev.IsNil() {
					continue
				}
				ev = ev.Elem()
			}
			if ev.Kind() == reflect.Struct {
				out = collectStructFields(ev, out)
				continue
			}
		}
		if !sf.IsExported() {
			continue
		}
		if name == "" {
			name = sf.Name
		}
		var omitempty, omitzero, asString bool
		for opt := range strings.SplitSeq(opts, ",") {
			switch opt {
			case "omitempty":
				omitempty = true
			case "omitzero":
				omitzero = true
			case "string":
				asString = true
			}
		}
		out = append(out, structFieldVal{
			name:      name,
			val:       fv,
			omitempty: omitempty,
			omitzero:  omitzero,
			asString:  asString,
		})
	}
	return out
}

func isEmptyJSONValue(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	}
	return false
}

func marshalStructWithOrdered(rv reflect.Value) ([]byte, error) {
	fields := collectStructFields(rv, nil)
	slices.SortFunc(fields, func(a, b structFieldVal) int {
		return strings.Compare(a.name, b.name)
	})
	var out bytes.Buffer
	out.WriteByte('{')
	written := 0
	for _, f := range fields {
		if f.omitempty && isEmptyJSONValue(f.val) {
			continue
		}
		if f.omitzero && f.val.IsZero() {
			continue
		}
		if written > 0 {
			out.WriteByte(',')
		}
		kb, err := encodeStringNoHTML(f.name)
		if err != nil {
			return nil, err
		}
		var vb []byte
		if f.asString {
			wrapType := reflect.StructOf([]reflect.StructField{{
				Name: "V",
				Type: f.val.Type(),
				Tag:  `json:",string"`,
			}})
			wrap := reflect.New(wrapType).Elem()
			wrap.Field(0).Set(f.val)
			var buf bytes.Buffer
			enc := json.NewEncoder(&buf)
			enc.SetEscapeHTML(false)
			if err := enc.Encode(wrap.Interface()); err != nil {
				return nil, err
			}
			raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
			if _, after, ok := bytes.Cut(raw, []byte(`:`)); ok && len(after) > 0 && after[len(after)-1] == '}' {
				vb = after[:len(after)-1]
			} else {
				vb = raw
			}
		} else {
			if f.val.CanAddr() && !hasCustomMarshaler(f.val.Type()) && hasCustomMarshaler(reflect.PointerTo(f.val.Type())) {
				vb, err = Marshal(f.val.Addr().Interface())
			} else {
				vb, err = Marshal(f.val.Interface())
			}
			if err != nil {
				return nil, err
			}
		}
		out.Write(kb)
		out.WriteByte(':')
		out.Write(vb)
		written++
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

func SHA256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func encodeStringNoHTML(s string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func writeCanonical(buf *bytes.Buffer, v any) error {
	switch tv := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if tv {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case json.Number:
		buf.WriteString(tv.String())
	case string:
		b, err := encodeStringNoHTML(tv)
		if err != nil {
			return err
		}
		buf.Write(b)
	case []any:
		buf.WriteByte('[')
		for i, elem := range tv {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, elem); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(tv))
		for k := range tv {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, err := encodeStringNoHTML(k)
			if err != nil {
				return err
			}
			buf.Write(kb)
			buf.WriteByte(':')
			if err := writeCanonical(buf, tv[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		enc := json.NewEncoder(buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(tv); err != nil {
			return err
		}
		if buf.Len() > 0 && buf.Bytes()[buf.Len()-1] == '\n' {
			buf.Truncate(buf.Len() - 1)
		}
	}
	return nil
}
