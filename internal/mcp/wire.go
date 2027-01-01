package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"

	"agy-dart/internal/security"
	"agy-dart/internal/utf8cap"
)

const DefaultWireCap = utf8cap.MaxWireBytes

type Profile uint8

const (
	Compact Profile = iota
	Full
)

type Payload struct {
	Text       string
	IsError    bool
	Structured json.RawMessage
}

type Reply interface {
	Fit(b utf8cap.Budget) Payload
}

type textReply struct {
	text    string
	isError bool
}

func (r textReply) Fit(b utf8cap.Budget) Payload {
	t := utf8cap.WellFormed(r.text)
	if int(b) >= 0 && utf8cap.EscapedLen(t) > int(b) {
		t = utf8cap.TruncateEscaped(t, b)
	}
	return Payload{Text: t, IsError: r.isError}
}

func Text(s string) Reply {
	return textReply{text: s}
}

func Errorf(format string, a ...any) Reply {
	return textReply{text: fmt.Sprintf(format, a...), isError: true}
}

type fittedReply func(utf8cap.Budget) Payload

func (fn fittedReply) Fit(b utf8cap.Budget) Payload { return fn(b) }

func Fitted(fn func(utf8cap.Budget) Payload) Reply {
	return fittedReply(fn)
}

type frame []byte

type replyWire struct {
	id       json.RawMessage
	capBytes int
}

type preparedReply struct {
	Reply
	wire  *replyWire
	frame frame
}

// PrepareReply lets a tool account for the final text inside its existing
// transaction. Only the call that supplied the envelope can reuse the frame.
func (c Call) PrepareReply(r Reply) (Reply, Payload) {
	if c.wire == nil {
		// Direct in-process calls have no JSON-RPC envelope.
		return r, r.Fit(utf8cap.MaxWireBytes)
	}
	data, payload := c.encodeBounded(r)
	return &preparedReply{Reply: r, wire: c.wire, frame: data}, payload
}

// ObserveReply reports the payload after wire redaction and fitting. Direct
// callers such as the CLI supply their own budget later, in Fit.
func (c Call) ObserveReply(r Reply, observe func(Payload)) Reply {
	if c.wire == nil {
		return Fitted(func(b utf8cap.Budget) Payload {
			p := r.Fit(b)
			observe(p)
			return p
		})
	}
	ready, p := c.PrepareReply(r)
	observe(p)
	return ready
}

type rpcTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type rpcToolResult struct {
	Content           []rpcTextContent `json:"content"`
	StructuredContent json.RawMessage  `json:"structuredContent,omitempty"`
	IsError           bool             `json:"isError"`
}

type rpcToolResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  rpcToolResult   `json:"result"`
}

func marshalToolEnvelope(id json.RawMessage, text string, isError bool, structured json.RawMessage) ([]byte, error) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	env := rpcToolResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: rpcToolResult{
			Content:           []rpcTextContent{{Type: "text", Text: text}},
			StructuredContent: structured,
			IsError:           isError,
		},
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(env); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func newWireCall(id json.RawMessage, capBytes int) Call {
	if capBytes <= 0 {
		capBytes = DefaultWireCap
	}
	if len(id) == 0 {
		id = json.RawMessage("null")
	}

	emptyEnv, err := marshalToolEnvelope(id, "", false, nil)
	if err != nil {
		emptyEnv = []byte(`{"jsonrpc":"2.0","id":null,"result":{"content":[{"type":"text","text":""}],"isError":false}}`)
	}
	const ndjsonNewlineBytes = 1
	overhead := len(emptyEnv) + ndjsonNewlineBytes
	return Call{wire: &replyWire{id: id, capBytes: capBytes}, TextBudget: utf8cap.Budget(max(0, capBytes-overhead))}
}

func (c Call) encodeBounded(r Reply) (frame, Payload) {
	id, capBytes := c.wire.id, c.wire.capBytes
	p := r.Fit(c.TextBudget)
	cleanText := utf8cap.WellFormed(p.Text)
	redactedText, _ := security.Redact(cleanText)
	p.Text = utf8cap.WellFormed(redactedText)

	var structured json.RawMessage
	if len(p.Structured) > 0 {
		redactedStruct, _ := security.Redact(utf8cap.WellFormed(string(p.Structured)))
		if json.Valid([]byte(redactedStruct)) {
			structured = json.RawMessage(redactedStruct)
		}
	}

	wire, err := marshalToolEnvelope(id, p.Text, p.IsError, structured)
	if err == nil && len(wire)+1 <= capBytes {
		p.Structured = structured
		return frame(wire), p
	}

	p.Structured = nil
	if len(structured) > 0 {
		wire, err = marshalToolEnvelope(id, p.Text, p.IsError, nil)
		if err == nil && len(wire)+1 <= capBytes {
			return frame(wire), p
		}
	}

	emptyWithFlag, emptyErr := marshalToolEnvelope(id, "", p.IsError, nil)
	if emptyErr == nil {
		textBudget := capBytes - len(emptyWithFlag) - 1
		if textBudget < 0 {
			textBudget = 0
		}
		truncated := utf8cap.TruncateEscaped(p.Text, utf8cap.Budget(textBudget))
		wire, err = marshalToolEnvelope(id, truncated, p.IsError, nil)
		if err == nil && len(wire)+1 <= capBytes {
			p.Text = truncated
			return frame(wire), p
		}
		if len(emptyWithFlag)+1 <= capBytes {
			return frame(emptyWithFlag), Payload{IsError: p.IsError}
		}
	}

	fallback, _ := marshalToolEnvelope(json.RawMessage("null"), "", p.IsError, nil)
	return frame(fallback), Payload{IsError: p.IsError}
}

func encodeControl(v any) (frame, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return frame(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}
